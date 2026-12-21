//go:build !sonic_compat && riscv64 && go1.21 && ((go1.26 && riscv64.rva22u64) || sonic_scalar)

/*
 * Copyright 2026 ByteDance Inc.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package optdec

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"github.com/bytedance/sonic/internal/decoder/consts"
)

func TestAsSliceEfacePropagatesElementError(t *testing.T) {
	// Parse with _F_use_number so 1e999 is stored as KNumber on the tape,
	// then clear _F_use_number so AsEface attempts float64 conversion and fails
	// with a range error inside AsSliceEface.
	p := newParserImpl(`[1, 1e999, "ok"]`, 0, 1<<_F_use_number)
	p.keepUseNumber = true
	defer p.free()

	code := p.parse()
	if code != 0 {
		t.Fatalf("unexpected parse error code: %v", code)
	}
	p.options = 0
	ctx := p.initDecodeContext(p.snapshotDocument(), 0, sliceEfaceType)

	root := ctx.Root()
	var dst []interface{}
	err := root.AsSliceEface(ctx, unsafe.Pointer(&dst))
	if err == nil {
		t.Fatalf("expected AsSliceEface to return element decode error, got nil")
	}
	if e, ok := err.(localSyntaxError); !ok || e.Code != 8 || e.Pos != 9 {
		t.Fatalf("expected float infinity at 9, got %#v", err)
	}
	if len(dst) != 3 || dst[0] != float64(1) || dst[1] != nil || dst[2] != "ok" {
		t.Fatalf("unexpected dst slice: %#v", dst)
	}
}

func TestSchemaProjBytesFieldZeroFallback(t *testing.T) {
	type bytesEnvelope struct {
		ID      int64    `json:"id"`
		Name    string   `json:"name"`
		Payload []byte   `json:"payload"`
		Extra   []byte   `json:"extra"`
		Tags    []string `json:"tags"`
	}

	var probe bytesEnvelope
	_, _, _, proj, err := unpackAndCompileRoot(&probe)
	if err != nil {
		t.Fatalf("unpackAndCompileRoot failed: %v", err)
	}
	if proj == nil {
		t.Fatalf("expected non-nil projPlan for bytesEnvelope")
	}

	rawBytes := bytes.Repeat([]byte("sonic-zero-copy-bytes-"), 12)
	b64 := base64.StdEncoding.EncodeToString(rawBytes)
	paddingNoise := strings.Repeat("n", 520)

	cases := []string{
		fmt.Sprintf(`{"id":101,"name":"base64-case","skip":%q,"payload":%q,"extra":null,"tags":["a","b"]}`, paddingNoise, b64),
		fmt.Sprintf(`{"id":102,"name":"array-case","skip":%q,"payload":[1,2,3,254,255],"extra":"YWJj","tags":["x"]}`, paddingNoise),
		fmt.Sprintf(`{"id":103,"name":"null-case","skip":%q,"payload":null,"extra":[],"tags":[]}`, paddingNoise),
	}

	for idx, js := range cases {
		if len(js) < 512 {
			t.Fatalf("case %d length %d must be >= 512", idx, len(js))
		}
		if !proj.shouldUse(len(js)) {
			t.Fatalf("case %d expected proj.shouldUse(%d) == true", idx, len(js))
		}

		beforeFallback := loadSchemaFallbackCount()
		var got, want bytesEnvelope
		if err := json.Unmarshal([]byte(js), &want); err != nil {
			t.Fatalf("case %d stdlib unmarshal: %v", idx, err)
		}
		if _, _, err := DecodeOne(js, 1<<_F_validate_string, &got); err != nil {
			t.Fatalf("case %d DecodeOne failed: %v", idx, err)
		}
		if schemaDiagEnabled {
			if afterFallback := loadSchemaFallbackCount(); afterFallback != beforeFallback {
				t.Fatalf("case %d triggered %d schema fallback(s) (expected 0)", idx, afterFallback-beforeFallback)
			}
		}
		gotDirect, usedSchema, errDirect := decodeViaSchemaOrFullWithInit[bytesEnvelope](js, 1<<_F_validate_string, nil)
		if errDirect != nil || !usedSchema || !reflect.DeepEqual(gotDirect, want) {
			t.Fatalf("case %d direct schema check failed: usedSchema=%v err=%v", idx, usedSchema, errDirect)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d mismatch: got %+v, want %+v", idx, got, want)
		}
	}
}

func TestNegativeZeroFloatSignbitConsistency(t *testing.T) {
	type flatFloats struct {
		F64 float64 `json:"f64"`
		F32 float32 `json:"f32"`
	}
	type nonFlatFloats struct {
		F64  float64  `json:"f64"`
		F32  float32  `json:"f32"`
		PF64 *float64 `json:"pf64"`
		PF32 *float32 `json:"pf32"`
		Tags []string `json:"tags"`
	}

	inputs := []struct {
		numLit  string
		wantNeg bool
	}{
		{"-0", true},
		{"-0.0", true},
		{"-0e0", true},
		{"0", false},
		{"0.0", false},
	}

	for _, tc := range inputs {
		// Verify stdlib signbit baseline first.
		var stdF64 float64
		if err := json.Unmarshal([]byte(tc.numLit), &stdF64); err != nil {
			t.Fatalf("stdlib %s: %v", tc.numLit, err)
		}
		if math.Signbit(stdF64) != tc.wantNeg {
			t.Fatalf("stdlib signbit mismatch for %s", tc.numLit)
		}

		// 1. Root float64 & any
		var rootF64 float64
		if _, _, err := DecodeOne(tc.numLit, 0, &rootF64); err != nil {
			t.Fatalf("root float64 %s: %v", tc.numLit, err)
		}
		if rootF64 != 0 || math.Signbit(rootF64) != tc.wantNeg {
			t.Fatalf("root float64 %s: got %v (signbit=%v), want signbit=%v", tc.numLit, rootF64, math.Signbit(rootF64), tc.wantNeg)
		}

		var rootAny any
		if _, _, err := DecodeOne(tc.numLit, 0, &rootAny); err != nil {
			t.Fatalf("root any %s: %v", tc.numLit, err)
		}
		af := rootAny.(float64)
		if af != 0 || math.Signbit(af) != tc.wantNeg {
			t.Fatalf("root any %s: got %v (signbit=%v), want signbit=%v", tc.numLit, af, math.Signbit(af), tc.wantNeg)
		}

		// 2. Flat struct direct path
		flatJS := fmt.Sprintf(`{"f64":%s,"f32":%s}`, tc.numLit, tc.numLit)
		var ff flatFloats
		if _, _, err := DecodeOne(flatJS, 0, &ff); err != nil {
			t.Fatalf("flatFloats %s: %v", tc.numLit, err)
		}
		if math.Signbit(ff.F64) != tc.wantNeg || math.Signbit(float64(ff.F32)) != tc.wantNeg {
			t.Fatalf("flatFloats %s signbit mismatch: f64=%v f32=%v", tc.numLit, math.Signbit(ff.F64), math.Signbit(float64(ff.F32)))
		}

		// 3. Non-flat struct (both <512B full parse and >=512B schema scan, plus pointer floats)
		for _, padLen := range []int{10, 600} {
			nfJS := fmt.Sprintf(`{"skip":%q,"f64":%s,"f32":%s,"pf64":%s,"pf32":%s,"tags":["a"]}`,
				strings.Repeat("p", padLen), tc.numLit, tc.numLit, tc.numLit, tc.numLit)
			var nf nonFlatFloats
			if _, _, err := DecodeOne(nfJS, 0, &nf); err != nil {
				t.Fatalf("nonFlatFloats(%d) %s: %v", padLen, tc.numLit, err)
			}
			if math.Signbit(nf.F64) != tc.wantNeg ||
				math.Signbit(float64(nf.F32)) != tc.wantNeg ||
				math.Signbit(*nf.PF64) != tc.wantNeg ||
				math.Signbit(float64(*nf.PF32)) != tc.wantNeg {
				t.Fatalf("nonFlatFloats(%d) %s signbit mismatch", padLen, tc.numLit)
			}
		}
	}
}

func TestScanNumberScalarSinglePassBoundaries(t *testing.T) {
	type numEnvelope struct {
		A float64 `json:"a"`
		B uint64  `json:"b"`
		C float64 `json:"c"`
		S []int   `json:"s"`
	}

	// Sweep padding lengths so numbers land before tailStart, between tailStart and safe64,
	// straddling safe64, and inside the final 64 bytes.
	for pad := 300; pad <= 620; pad += 13 {
		for tailPad := 0; tailPad <= 90; tailPad += 9 {
			js := fmt.Sprintf(
				`{"head":%q,"a":-123456.7890125e-3,"b":18446744073709551615,"s":[1,2],"c":98765432109876543210.5,"tail":%q}`,
				strings.Repeat("h", pad), strings.Repeat("t", tailPad),
			)
			var got, want numEnvelope
			if err := json.Unmarshal([]byte(js), &want); err != nil {
				t.Fatalf("stdlib: %v", err)
			}
			before := loadSchemaFallbackCount()
			if _, _, err := DecodeOne(js, 0, &got); err != nil {
				t.Fatalf("DecodeOne pad=%d tailPad=%d: %v", pad, tailPad, err)
			}
			if schemaDiagEnabled && loadSchemaFallbackCount() != before {
				t.Fatalf("unexpected schema fallback on valid numbers at pad=%d tailPad=%d", pad, tailPad)
			}
			gotDirect, usedSchema, errDirect := decodeViaSchemaOrFullWithInit[numEnvelope](js, 0, nil)
			if errDirect != nil || !usedSchema || !reflect.DeepEqual(gotDirect, want) {
				t.Fatalf("unexpected schema fallback or mismatch at pad=%d tailPad=%d: usedSchema=%v err=%v", pad, tailPad, usedSchema, errDirect)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("mismatch at pad=%d tailPad=%d: got=%+v want=%+v", pad, tailPad, got, want)
			}
		}
	}

	// Malformed numbers must be rejected across both middle and tail positions.
	badNums := []string{"01", "-01", "1.2.3", "1e+", "1.", "-"}
	for _, bad := range badNums {
		for _, tailPad := range []int{4, 70, 300} {
			js := fmt.Sprintf(`{"head":%q,"a":%s,"s":[1],"tail":%q}`, strings.Repeat("h", 400), bad, strings.Repeat("t", tailPad))
			var dst numEnvelope
			if _, _, err := DecodeOne(js, 0, &dst); err == nil {
				t.Fatalf("expected error for malformed number %q (tailPad=%d)", bad, tailPad)
			}
		}
	}
}

func TestFlatStructExtendedTypesAndNested(t *testing.T) {
	type nestedMeta struct {
		Ver   uint16  `json:"ver"`
		Flags uint8   `json:"flags"`
		Delta int8    `json:"delta"`
		Code  int16   `json:"code"`
		Note  *string `json:"note"`
	}
	type nestedAuthor struct {
		ID   int64      `json:"id"`
		Name string     `json:"name"`
		Meta nestedMeta `json:"meta"`
	}
	type extendedFlat struct {
		I8     int8         `json:"i8"`
		I16    int16        `json:"i16"`
		U8     uint8        `json:"u8"`
		U16    uint16       `json:"u16"`
		PI8    *int8        `json:"pi8"`
		PI16   *int16       `json:"pi16"`
		PI32   *int32       `json:"pi32"`
		PI64   *int64       `json:"pi64"`
		PInt   *int         `json:"pint"`
		PU8    *uint8       `json:"pu8"`
		PU16   *uint16      `json:"pu16"`
		PU32   *uint32      `json:"pu32"`
		PU64   *uint64      `json:"pu64"`
		PUint  *uint        `json:"puint"`
		PBool  *bool        `json:"pbool"`
		PF32   *float32     `json:"pf32"`
		PF64   *float64     `json:"pf64"`
		PStr   *string      `json:"pstr"`
		BigStr *string      `json:"big_str"`
		Author nestedAuthor `json:"author"`
	}

	var probe extendedFlat
	if _, _, _, _, err := unpackAndCompileRoot(&probe); err != nil {
		t.Fatalf("unpackAndCompileRoot failed: %v", err)
	}

	bigVal := strings.Repeat("B", 1500)
	js := fmt.Sprintf(`{
		"i8":-128,"i16":-32768,"u8":255,"u16":65535,
		"pi8":127,"pi16":32767,"pi32":-2147483648,"pi64":-9223372036854775808,"pint":42,
		"pu8":200,"pu16":50000,"pu32":4000000000,"pu64":18446744073709551615,"puint":99,
		"pbool":true,"pf32":-1.5,"pf64":3.141592653589793,"pstr":"copied-ptr","big_str":%q,
		"author":{"id":77,"name":"alice","meta":{"ver":3,"flags":9,"delta":-5,"code":1024,"note":"nested-ptr"}}
	}`, bigVal)

	// Verify UseNumber and UseInt64 options do not block tryDecodeFlatStruct.
	for _, opts := range []uint64{
		0,
		(1 << _F_copy_string) | (1 << _F_validate_string),
		(1 << _F_use_number) | (1 << _F_copy_string),
		(1 << _F_use_int64),
	} {
		var got, want extendedFlat
		if err := json.Unmarshal([]byte(js), &want); err != nil {
			t.Fatalf("stdlib: %v", err)
		}
		if _, _, err := DecodeOne(js, opts, &got); err != nil {
			t.Fatalf("DecodeOne opts=%#x: %v", opts, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("opts=%#x mismatch:\ngot:  %+v\nwant: %+v", opts, got, want)
		}
	}

	// Verify duplicate key {"pi64": null, "pi64": 99} does NOT mutate pre-existing pointee!
	origPointee := int64(42)
	keepPointee := int32(10)
	dst := extendedFlat{
		PI64: &origPointee,
		PI32: &keepPointee,
	}
	dupNullThenVal := `{"pi64":null,"pi64":99,"pi32":77,"author":null}`
	stdOrig := int64(42)
	stdKeep := int32(10)
	stdDst := extendedFlat{
		PI64: &stdOrig,
		PI32: &stdKeep,
	}
	if err := json.Unmarshal([]byte(dupNullThenVal), &stdDst); err != nil {
		t.Fatalf("stdlib dupNullThenVal: %v", err)
	}
	if _, _, err := DecodeOne(dupNullThenVal, 0, &dst); err != nil {
		t.Fatalf("DecodeOne dupNullThenVal: %v", err)
	}
	if origPointee != 42 {
		t.Fatalf("origPointee was mutated to %d after null->99 (expected 42, stdOrig=%d)", origPointee, stdOrig)
	}
	if *dst.PI64 != 99 || dst.PI64 == &origPointee {
		t.Fatalf("expected fresh *int64(99), got %v", *dst.PI64)
	}
	if dst.PI32 != &keepPointee || keepPointee != 77 {
		t.Fatalf("expected non-nulled pre-existing pointer to be reused in place, keepPointee=%d", keepPointee)
	}

	// Verify syntax error leaves pre-populated struct 100% untouched.
	untouchedVal := int64(555)
	guardDst := extendedFlat{
		I8:   12,
		PI64: &untouchedVal,
		Author: nestedAuthor{
			ID:   888,
			Name: "keep-author",
		},
	}
	if _, _, err := DecodeOne(`{"i8":99,"pi64":null,"author":{"id":1,"name":"mutated"}, broken}`, 0, &guardDst); err == nil {
		t.Fatalf("expected DecodeOne to return error on syntax error")
	}
	if guardDst.I8 != 12 || guardDst.PI64 != &untouchedVal || untouchedVal != 555 || guardDst.Author.ID != 888 || guardDst.Author.Name != "keep-author" {
		t.Fatalf("syntax error mutated target: %+v", guardDst)
	}
}

func TestSchemaProjDeterministicStatelessAdmission(t *testing.T) {
	type wideBounded36 struct {
		F01, F02, F03, F04, F05, F06, F07, F08, F09, F10 int64
		F11, F12, F13, F14, F15, F16, F17, F18, F19, F20 int64
		S21, S22, S23, S24, S25, S26, S27, S28           string
		S29, S30, S31, S32, S33, S34, S35, S36           string
	}
	type wideBounded40 struct {
		wideBounded36
		S37, S38, S39, S40 string
	}
	var dst1, dst2 wideBounded36
	_, _, _, proj36, err := unpackAndCompileRoot(&dst1)
	if err != nil {
		t.Fatalf("unpackAndCompileRoot: %v", err)
	}
	if proj36 == nil || !proj36.isBounded || proj36.totalFields != 36 {
		t.Fatalf("unexpected projPlan: %+v", proj36)
	}

	var w40 wideBounded40
	_, _, _, proj40, err := unpackAndCompileRoot(&w40)
	if err != nil || proj40 == nil || !proj40.isBounded || proj40.totalFields != 40 || proj40.maxStructWidth != 40 {
		t.Fatalf("unexpected wideBounded40 projPlan: %+v (err=%v)", proj40, err)
	}

	var denseSB, sparseSB strings.Builder
	denseSB.WriteByte('{')
	sparseSB.WriteByte('{')
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&denseSB, `"F%02d":%d,`, i, i)
		fmt.Fprintf(&sparseSB, `"F%02d":%d,`, i, i)
	}
	sparseSB.WriteString(`"unused_arr":[` + strings.Repeat(`{"x":1,"y":"ignored-payload"},`, 80) + `{"x":0}],`)
	blob := strings.Repeat("d", 300)
	for i := 21; i <= 36; i++ {
		sep := ","
		if i == 36 {
			sep = "}"
		}
		fmt.Fprintf(&denseSB, `"S%02d":%q%s`, i, blob, sep)
		fmt.Fprintf(&sparseSB, `"S%02d":"short"%s`, i, sep)
	}
	denseJSON := denseSB.String()
	sparseJSON := sparseSB.String()

	// 1. Stateless admission: repeated dense calls MUST NOT suppress subsequent sparse calls on any target address.
	if !proj36.shouldUseOpts(len(sparseJSON), 0) {
		t.Fatalf("expected sparse wideBounded36 (%dB) to use schema projection", len(sparseJSON))
	}
	for i := 0; i < 8; i++ {
		if _, _, err := DecodeOne(denseJSON, 0, &dst1); err != nil {
			t.Fatalf("DecodeOne dense #%d: %v", i, err)
		}
	}
	if !proj36.shouldUseOpts(len(sparseJSON), 0) {
		t.Fatalf("stateless admission violated: dense history altered proj36.shouldUseOpts")
	}
	if _, _, err := DecodeOne(sparseJSON, 0, &dst2); err != nil {
		t.Fatalf("DecodeOne sparse after dense: %v", err)
	}

	// 2. Platform-independent deterministic threshold on >=40-field wide bounded structs.
	if proj40.shouldUseOpts(4096, 0) {
		t.Fatalf("expected 40-field bounded struct at 4KB without NoValidateJSON to stay on linear Runs across all OSes")
	}
	if !proj40.shouldUseOpts(40*schemaWideStructBytesPerField, 0) {
		t.Fatalf("expected 40-field bounded struct at >=20KB to use schema projection")
	}
	if !proj40.shouldUseOpts(4096, 1<<_F_no_validate_json) {
		t.Fatalf("expected 40-field bounded struct at 4KB with NoValidateJSON to use schema projection")
	}
}

func TestFlatStructPreNullPointeeSemantics(t *testing.T) {
	type nestedPtrChild struct {
		P    *int64  `json:"p"`
		PStr *string `json:"pstr"`
	}
	type rootOnlyPtr struct {
		P    *int64  `json:"p"`
		PStr *string `json:"pstr"`
	}
	type nestedPlanPtr struct {
		Top   *int32         `json:"top"`
		Child nestedPtrChild `json:"child"`
	}

	var r0 rootOnlyPtr
	if _, _, _, _, err := unpackAndCompileRoot(&r0); err != nil {
		t.Fatalf("unpackAndCompileRoot rootOnlyPtr: %v", err)
	}
	var n0 nestedPlanPtr
	if _, _, _, _, err := unpackAndCompileRoot(&n0); err != nil {
		t.Fatalf("unpackAndCompileRoot nestedPlanPtr: %v", err)
	}

	rootCases := []string{
		`{"p":1,"p":null}`,
		`{"p":1,"p":2,"p":null}`,
		`{"p":1,"p":null,"p":3}`,
		`{"p":1,"p":null,"p":3,"p":null}`,
		`{"pstr":"mutated","pstr":null}`,
		`{"pstr":"mutated","pstr":null,"pstr":"fresh"}`,
	}
	for _, opts := range []uint64{0, 1 << _F_copy_string} {
		for _, js := range rootCases {
			gotInt, wantInt := int64(99), int64(99)
			gotStr, wantStr := "orig", "orig"
			got := rootOnlyPtr{P: &gotInt, PStr: &gotStr}
			want := rootOnlyPtr{P: &wantInt, PStr: &wantStr}
			if err := json.Unmarshal([]byte(js), &want); err != nil {
				t.Fatalf("stdlib %s: %v", js, err)
			}
			if _, _, err := DecodeOne(js, opts, &got); err != nil {
				t.Fatalf("DecodeOne %s opts=%#x: %v", js, opts, err)
			}
			if !reflect.DeepEqual(got, want) || gotInt != wantInt || gotStr != wantStr {
				t.Fatalf("root %s opts=%#x mismatch:\n got=(%+v, gotInt=%d, gotStr=%q)\nwant=(%+v, wantInt=%d, wantStr=%q)",
					js, opts, got, gotInt, gotStr, want, wantInt, wantStr)
			}
		}
	}

	nestedCases := []string{
		`{"top":5,"top":null,"child":{"p":11,"p":null,"pstr":"nested-mut","pstr":null}}`,
		`{"top":5,"top":null,"top":8,"child":{"p":11,"p":null,"p":22,"pstr":"nested-mut","pstr":null,"pstr":"nested-fresh"}}`,
	}
	for _, opts := range []uint64{0, 1 << _F_copy_string} {
		for _, js := range nestedCases {
			gotTop, wantTop := int32(70), int32(70)
			gotInt, wantInt := int64(99), int64(99)
			gotStr, wantStr := "orig", "orig"
			got := nestedPlanPtr{Top: &gotTop, Child: nestedPtrChild{P: &gotInt, PStr: &gotStr}}
			want := nestedPlanPtr{Top: &wantTop, Child: nestedPtrChild{P: &wantInt, PStr: &wantStr}}
			if err := json.Unmarshal([]byte(js), &want); err != nil {
				t.Fatalf("stdlib nested %s: %v", js, err)
			}
			if _, _, err := DecodeOne(js, opts, &got); err != nil {
				t.Fatalf("DecodeOne nested %s opts=%#x: %v", js, opts, err)
			}
			if !reflect.DeepEqual(got, want) || gotTop != wantTop || gotInt != wantInt || gotStr != wantStr {
				t.Fatalf("nested %s opts=%#x mismatch:\n got=(%+v, gotTop=%d, gotInt=%d, gotStr=%q)\nwant=(%+v, wantTop=%d, wantInt=%d, wantStr=%q)",
					js, opts, got, gotTop, gotInt, gotStr, want, wantTop, wantInt, wantStr)
			}
		}
	}

	// Verify syntax error after {"p": 1, "p": null, ...} leaves pre-existing pointee 100% untouched.
	guardInt := int64(555)
	guard := rootOnlyPtr{P: &guardInt}
	if _, _, err := DecodeOne(`{"p":1,"p":null, broken}`, 0, &guard); err == nil {
		t.Fatalf("expected DecodeOne to fail on syntax error")
	}
	if guard.P != &guardInt || guardInt != 555 {
		t.Fatalf("syntax error mutated guard: P=%v guardInt=%d", guard.P, guardInt)
	}
}

func TestFromObjFastUseNumberAndUseInt64(t *testing.T) {
	// Struct with slice field so it bypasses flatDirect and exercises structDecoder.FromDom (Tape path),
	// while containing zero interface{} anywhere in its type graph.
	type nestedConcrete struct {
		Count int64   `json:"count"`
		Score float64 `json:"score"`
	}
	type concreteTapeStruct struct {
		ID     int64          `json:"id"`
		Name   string         `json:"name"`
		Values [][]int64      `json:"values"`
		Sub    nestedConcrete `json:"sub"`
	}
	type nestedWithAny struct {
		Payload any `json:"payload"`
	}
	type outerWithNestedAny struct {
		ID  int64         `json:"id"`
		Sub nestedWithAny `json:"sub"`
	}

	var c concreteTapeStruct
	_, _, decConcrete, _, err := unpackAndCompileRoot(&c)
	if err != nil {
		t.Fatalf("unpackAndCompileRoot concrete: %v", err)
	}
	sdConcrete := decConcrete.(*structDecoder)
	if !sdConcrete.fast || !sdConcrete.noInterface {
		t.Fatalf("expected concreteTapeStruct fast=true noInterface=true, got fast=%v noInterface=%v", sdConcrete.fast, sdConcrete.noInterface)
	}

	var o outerWithNestedAny
	_, _, decAny, _, err := unpackAndCompileRoot(&o)
	if err != nil {
		t.Fatalf("unpackAndCompileRoot any: %v", err)
	}
	sdAny := decAny.(*structDecoder)
	if sdAny.noInterface {
		t.Fatalf("expected outerWithNestedAny (nested interface{}) to have noInterface=false")
	}

	concreteJSON := `{"id":9007199254740993,"name":"tape-fast","values":[[1,2,3]],"sub":{"count":42,"score":-0},"unknown_big":1e999}`
	var gotNum, gotI64 concreteTapeStruct
	if _, _, err := DecodeOne(concreteJSON, 1<<_F_use_number, &gotNum); err != nil {
		t.Fatalf("DecodeOne concrete UseNumber: %v", err)
	}
	if gotNum.ID != 9007199254740993 || gotNum.Name != "tape-fast" || len(gotNum.Values) != 1 || len(gotNum.Values[0]) != 3 || gotNum.Sub.Count != 42 || !math.Signbit(gotNum.Sub.Score) {
		t.Fatalf("unexpected concrete UseNumber result: %+v", gotNum)
	}

	concreteValidJSON := `{"id":9007199254740993,"name":"tape-fast","values":[[1,2,3]],"sub":{"count":42,"score":-0}}`
	if _, _, err := DecodeOne(concreteValidJSON, 1<<_F_use_int64, &gotI64); err != nil {
		t.Fatalf("DecodeOne concrete UseInt64: %v", err)
	}
	if !reflect.DeepEqual(gotI64, gotNum) {
		t.Fatalf("UseInt64 vs UseNumber mismatch: %+v vs %+v", gotI64, gotNum)
	}

	if !sdConcrete.canFastObj(1<<_F_use_number) || !sdConcrete.canFastObj(1<<_F_use_int64) {
		t.Fatalf("expected sdConcrete.canFastObj=true under UseNumber/UseInt64")
	}
	if !sdAny.canFastObj(1<<_F_use_number) || !sdAny.canFastObj(1<<_F_use_int64) {
		t.Fatalf("expected sdAny.canFastObj=true under UseNumber/UseInt64 (numeric eface leaves delegate to AsEface)")
	}
	if sdAny.canFastObj(uint64(consts.OptionCaseSensitive)) || sdAny.canFastObj(uint64(OptionDisableUnknown)) {
		t.Fatalf("expected sdAny.canFastObj=false under CaseSensitive/DisableUnknown")
	}

	// Verify sliceDecoder.FromDom and mapStrKeyDecoder.FromDom also use fast struct path
	// when element type has no interface{} (P3-1), and honor UseNumber/UseInt64 otherwise.
	sliceJSON := `[` + concreteJSON + `,` + concreteValidJSON + `]`
	mapJSON := `{"k1":` + concreteJSON + `,"k2":` + concreteValidJSON + `}`
	for _, opt := range []uint64{1 << _F_use_number, 1 << _F_use_int64} {
		if opt == 1<<_F_use_int64 {
			sliceJSON = `[` + concreteValidJSON + `,` + concreteValidJSON + `]`
			mapJSON = `{"k1":` + concreteValidJSON + `,"k2":` + concreteValidJSON + `}`
		}
		var sVal []concreteTapeStruct
		if _, _, err := DecodeOne(sliceJSON, opt, &sVal); err != nil {
			t.Fatalf("DecodeOne []concreteTapeStruct opt=%d: %v", opt, err)
		}
		if len(sVal) != 2 || !reflect.DeepEqual(sVal[0], gotNum) || !reflect.DeepEqual(sVal[1], gotNum) {
			t.Fatalf("unexpected []concreteTapeStruct opt=%d: %+v", opt, sVal)
		}
		var sPtr []*concreteTapeStruct
		if _, _, err := DecodeOne(sliceJSON, opt, &sPtr); err != nil {
			t.Fatalf("DecodeOne []*concreteTapeStruct opt=%d: %v", opt, err)
		}
		if len(sPtr) != 2 || !reflect.DeepEqual(*sPtr[0], gotNum) || !reflect.DeepEqual(*sPtr[1], gotNum) {
			t.Fatalf("unexpected []*concreteTapeStruct opt=%d: %+v", opt, sPtr)
		}
		var mVal map[string]concreteTapeStruct
		if _, _, err := DecodeOne(mapJSON, opt, &mVal); err != nil {
			t.Fatalf("DecodeOne map[string]concreteTapeStruct opt=%d: %v", opt, err)
		}
		if len(mVal) != 2 || !reflect.DeepEqual(mVal["k1"], gotNum) || !reflect.DeepEqual(mVal["k2"], gotNum) {
			t.Fatalf("unexpected map[string]concreteTapeStruct opt=%d: %+v", opt, mVal)
		}
		var mPtr map[string]*concreteTapeStruct
		if _, _, err := DecodeOne(mapJSON, opt, &mPtr); err != nil {
			t.Fatalf("DecodeOne map[string]*concreteTapeStruct opt=%d: %v", opt, err)
		}
		if len(mPtr) != 2 || !reflect.DeepEqual(*mPtr["k1"], gotNum) || !reflect.DeepEqual(*mPtr["k2"], gotNum) {
			t.Fatalf("unexpected map[string]*concreteTapeStruct opt=%d: %+v", opt, mPtr)
		}
	}

	// Verify nested interface{} inside slice/map of structs STILL honors UseNumber and UseInt64!
	anyJSON := `{"id":7,"sub":{"payload":9007199254740993}}`
	var anyNum, anyI64 outerWithNestedAny
	if _, _, err := DecodeOne(anyJSON, 1<<_F_use_number, &anyNum); err != nil {
		t.Fatalf("DecodeOne any UseNumber: %v", err)
	}
	if jn, ok := anyNum.Sub.Payload.(json.Number); !ok || string(jn) != "9007199254740993" {
		t.Fatalf("expected json.Number, got %T (%v)", anyNum.Sub.Payload, anyNum.Sub.Payload)
	}
	if _, _, err := DecodeOne(anyJSON, 1<<_F_use_int64, &anyI64); err != nil {
		t.Fatalf("DecodeOne any UseInt64: %v", err)
	}
	if iv, ok := anyI64.Sub.Payload.(int64); !ok || iv != 9007199254740993 {
		t.Fatalf("expected int64, got %T (%v)", anyI64.Sub.Payload, anyI64.Sub.Payload)
	}
	var anySliceNum []outerWithNestedAny
	if _, _, err := DecodeOne(`[`+anyJSON+`]`, 1<<_F_use_number, &anySliceNum); err != nil {
		t.Fatalf("DecodeOne []outerWithNestedAny UseNumber: %v", err)
	}
	if jn, ok := anySliceNum[0].Sub.Payload.(json.Number); !ok || string(jn) != "9007199254740993" {
		t.Fatalf("expected []struct json.Number, got %T (%v)", anySliceNum[0].Sub.Payload, anySliceNum[0].Sub.Payload)
	}
	var anyMapI64 map[string]outerWithNestedAny
	if _, _, err := DecodeOne(`{"x":`+anyJSON+`}`, 1<<_F_use_int64, &anyMapI64); err != nil {
		t.Fatalf("DecodeOne map[string]outerWithNestedAny UseInt64: %v", err)
	}
	if iv, ok := anyMapI64["x"].Sub.Payload.(int64); !ok || iv != 9007199254740993 {
		t.Fatalf("expected map struct int64, got %T (%v)", anyMapI64["x"].Sub.Payload, anyMapI64["x"].Sub.Payload)
	}

	// Differential parity between fromObjFast and fromObjSlow (forced via OptionCaseSensitive)
	// across all numeric, string, bool, null, and container eface payloads under default / UseNumber / UseInt64.
	diffPayloads := []string{
		`{"id":1,"sub":{"payload":0}}`,
		`{"id":2,"sub":{"payload":-0}}`,
		`{"id":3,"sub":{"payload":-42}}`,
		`{"id":4,"sub":{"payload":9007199254740993}}`,
		`{"id":5,"sub":{"payload":18446744073709551615}}`,
		`{"id":6,"sub":{"payload":3.25}}`,
		`{"id":7,"sub":{"payload":1e400}}`,
		`{"id":8,"sub":{"payload":"hello\nworld"}}`,
		`{"id":9,"sub":{"payload":true}}`,
		`{"id":10,"sub":{"payload":false}}`,
		`{"id":11,"sub":{"payload":null}}`,
		`{"id":12,"sub":{"payload":{"a":1,"b":[2,3.5,"x"]}}}`,
	}
	for _, opt := range []uint64{0, 1 << _F_use_number, 1 << _F_use_int64, (1 << _F_use_number) | (1 << _F_copy_string)} {
		for _, src := range diffPayloads {
			var fastOut, slowOut outerWithNestedAny
			_, _, fastErr := DecodeOne(src, opt, &fastOut)
			_, _, slowErr := DecodeOne(src, opt|uint64(consts.OptionCaseSensitive), &slowOut)
			if (fastErr == nil) != (slowErr == nil) {
				t.Fatalf("opt=%d src=%s fastErr=%v slowErr=%v", opt, src, fastErr, slowErr)
			}
			if fastErr == nil && !reflect.DeepEqual(fastOut, slowOut) {
				t.Fatalf("opt=%d src=%s fast=%#v slow=%#v", opt, src, fastOut, slowOut)
			}
		}
	}
}

func TestNoValidateJSONSkipOptdec(t *testing.T) {
	// 1. flatDirect struct skipping deep (>64) unknown containers & long escaped/unescaped strings.
	type flatTarget struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Flag bool   `json:"flag"`
	}
	deepOpen := strings.Repeat(`{"nested":[`, 80)
	deepClose := strings.Repeat(`]}`, 80)
	longStr := strings.Repeat("alpha-beta-gamma-", 20) + `\"quoted\"` + strings.Repeat("-omega", 12)
	longRaw := "raw-\x01-\t-end-" + strings.Repeat("x", 160)

	deepJSON := fmt.Sprintf(`{"id":17,"skip_deep":%s%q%s,"skip_str":%q,"skip_raw":"`+longRaw+`","name":"ok","flag":true}`,
		deepOpen, longStr, deepClose, longStr)
	noValOpt := uint64(1 << _F_no_validate_json)

	// Force flatFailStreak == 0 after constructing target
	var got flatTarget
	if _, _, err := DecodeOne(deepJSON, noValOpt, &got); err != nil {
		t.Fatalf("flat NoValidateJSONSkip failed: %v", err)
	}
	if got.ID != 17 || got.Name != "ok" || !got.Flag {
		t.Fatalf("unexpected flatTarget result: %+v", got)
	}

	// Verify ValidateString still replaces invalid UTF-8 with \ufffd when matched or skipped strings contain non-UTF8 bytes.
	badUTF8WithMatched := fmt.Sprintf(`{"id":9,"skip_bad":{"k":"` + strings.Repeat("a", 80) + "\xff" + `"},"name":"ok` + "\xff" + `","flag":false}`)
	for _, extraOpt := range []uint64{0, 1 << _F_disable_urc} {
		var tmp flatTarget
		if _, _, err := DecodeOne(badUTF8WithMatched, noValOpt|(1<<_F_validate_string)|extraOpt, &tmp); err != nil {
			t.Fatalf("expected ValidateString (extraOpt=%#x) to replace invalid UTF-8, got error: %v", extraOpt, err)
		}
		if tmp.ID != 9 || tmp.Name != "ok\ufffd" || tmp.Flag {
			t.Fatalf("expected replacement character in matched field, got: %+v", tmp)
		}
	}
	guard := flatTarget{ID: 777, Name: "keep", Flag: true}

	// Syntax error in skipped container under NoValidateJSONSkip must rollback cleanly.
	brokenSkipped := fmt.Sprintf(`{"id":123,"skip_broken":{"a":[1,2,3,"` + strings.Repeat("z", 120))
	if _, _, err := DecodeOne(brokenSkipped, noValOpt, &guard); err == nil {
		t.Fatalf("expected error on unclosed skipped string")
	}
	if guard.ID != 777 || guard.Name != "keep" || !guard.Flag {
		t.Fatalf("syntax error mutated guard: %+v", guard)
	}

	// Matched string field MUST still reject invalid escape even when _F_no_validate_json is set.
	invalidMatched := `{"id":1,"name":"bad\qescape","flag":false}`
	if _, _, err := DecodeOne(invalidMatched, noValOpt, &guard); err == nil {
		t.Fatalf("expected invalid escape in matched string field to fail")
	}
	if guard.ID != 777 || guard.Name != "keep" || !guard.Flag {
		t.Fatalf("matched invalid escape mutated guard: %+v", guard)
	}

	// 2. schemaScanner struct (with []string slice -> proj != nil, flatSD == nil), zero fallback under NoValidateJSONSkip.
	type projTarget struct {
		ID      int64    `json:"id"`
		Tags    []string `json:"tags"`
		Name    string   `json:"name"`
		Payload []byte   `json:"payload"`
	}
	var probe projTarget
	_, _, _, proj, err := unpackAndCompileRoot(&probe)
	if err != nil {
		t.Fatalf("unpackAndCompileRoot failed: %v", err)
	}
	if proj == nil {
		t.Fatalf("expected proj != nil, got nil")
	}
	schemaJSON := fmt.Sprintf(`{"id":55,"tags":["t1","t2"],"audit":%s%q%s,"long_note":%q,"name":"schema-ok"}`,
		deepOpen, longStr, deepClose, longStr)
	if !proj.shouldUse(len(schemaJSON)) {
		t.Fatalf("expected proj.shouldUse(%d) == true", len(schemaJSON))
	}
	beforeFallback := loadSchemaFallbackCount()
	var gotProj projTarget
	if _, _, err := DecodeOne(schemaJSON, noValOpt|(1<<_F_copy_string), &gotProj); err != nil {
		t.Fatalf("schemaScanner NoValidateJSONSkip failed: %v", err)
	}
	if schemaDiagEnabled {
		if after := loadSchemaFallbackCount(); after != beforeFallback {
			t.Fatalf("schemaScanner triggered %d fallback(s) (expected 0)", after-beforeFallback)
		}
	}
	_, usedSchemaProj, errDirectProj := decodeViaSchemaOrFullWithInit[projTarget](schemaJSON, noValOpt|(1<<_F_copy_string), nil)
	if errDirectProj != nil || !usedSchemaProj {
		t.Fatalf("schemaScanner expected direct schema execution: usedSchema=%v err=%v", usedSchemaProj, errDirectProj)
	}
	if gotProj.ID != 55 || gotProj.Name != "schema-ok" || !reflect.DeepEqual(gotProj.Tags, []string{"t1", "t2"}) {
		t.Fatalf("unexpected projTarget result: %+v", gotProj)
	}

	// Same schemaScanner struct with ValidateString + NoValidateJSONSkip + invalid UTF-8 replaces invalid bytes in matched fields.
	badProjUTF8 := fmt.Sprintf(`{"id":55,"tags":["t1"],"audit":{"big":%q,"bad":"`+"\xff"+`"},"name":"x`+"\xff"+`"}`, longStr)
	var gotProjUTF8 projTarget
	if _, _, err := DecodeOne(badProjUTF8, noValOpt|(1<<_F_validate_string), &gotProjUTF8); err != nil {
		t.Fatalf("unexpected error in schemaScanner invalid UTF-8 replacement: %v", err)
	}
	if gotProjUTF8.Name != "x\ufffd" {
		t.Fatalf("expected replaced Name in schemaScanner, got %q", gotProjUTF8.Name)
	}
	var guardProj projTarget

	// 3. Semantic matrix for skipped strings without _F_no_validate_json:
	// - ConfigDefault (opts=0): allows raw < 0x20, rejects invalid escape \q
	// - ConfigStd (opts=_F_validate_string): rejects raw < 0x20, allows lone surrogate \uD800
	// - UseUnicodeErrors (_F_validate_string | _F_disable_urc): rejects lone surrogate \uD800
	rawCtrlLong := "lead-" + strings.Repeat("a", 80) + "\x01-tail"
	schemaRawCtrl := fmt.Sprintf(`{"id":1,"tags":["a"],"skip":"%s","name":"ok","pad":%q}`, rawCtrlLong, longStr)
	if _, _, err := DecodeOne(schemaRawCtrl, 0, &gotProj); err != nil {
		t.Fatalf("ConfigDefault should allow raw control byte in skipped string: %v", err)
	}
	if _, _, err := DecodeOne(schemaRawCtrl, 1<<_F_validate_string, &guardProj); err == nil {
		t.Fatalf("ConfigStd must reject raw control byte in skipped string")
	}

	invalidEscSkipped := fmt.Sprintf(`{"id":1,"tags":["a"],"skip":"`+strings.Repeat("b", 80)+`\q","name":"ok","pad":%q}`, longStr)
	if _, _, err := DecodeOne(invalidEscSkipped, 0, &guardProj); err == nil {
		t.Fatalf("ConfigDefault must reject invalid escape in skipped string")
	}

	loneSurrogateSkipped := fmt.Sprintf(`{"id":1,"tags":["a"],"skip":"`+strings.Repeat("c", 80)+`\uD800","name":"ok","pad":%q}`, longStr)
	if _, _, err := DecodeOne(loneSurrogateSkipped, 1<<_F_validate_string, &gotProj); err != nil {
		t.Fatalf("ConfigStd without UseUnicodeErrors should allow lone surrogate in skipped string: %v", err)
	}
	if _, _, err := DecodeOne(loneSurrogateSkipped, (1<<_F_validate_string)|(1<<_F_disable_urc), &guardProj); err == nil {
		t.Fatalf("OptionUseUnicodeErrors must reject lone surrogate in skipped string")
	}
}

func TestFlatContainersComprehensive(t *testing.T) {
	type author struct {
		Name string `json:"name"`
		Age  int64  `json:"age"`
		Male bool   `json:"male"`
	}
	type containerAll struct {
		I    []int     `json:"i"`
		I64  []int64   `json:"i64"`
		I32  []int32   `json:"i32"`
		U    []uint    `json:"u"`
		U64  []uint64  `json:"u64"`
		U32  []uint32  `json:"u32"`
		F64  []float64 `json:"f64"`
		F32  []float32 `json:"f32"`
		B    []bool    `json:"b"`
		S    []string  `json:"s"`
		ArrI [4]int32  `json:"arri"`
		ArrS [3]string `json:"arrs"`
		Auth []author  `json:"authors"`
	}
	var c0 containerAll
	if _, _, _, _, err := unpackAndCompileRoot(&c0); err != nil {
		t.Fatalf("unpackAndCompileRoot containerAll: %v", err)
	}

	// 1. Decode all scalar slices, strings (CopyString + zero-copy), fixed arrays, and flat []Struct.
	src1 := `{"i":[-1,2],"i64":[-99,100],"i32":[7,-8],"u":[1,2],"u64":[3,4],"u32":[5,6],"f64":[1.5,-0],"f32":[2.5,3.25],"b":[true,false],"s":["alpha","beta","gamma"],"arri":[10,20],"arrs":["x","y","z","dropme"],"authors":[{"name":"alice","age":30,"male":false},{"age":41,"unknown":{"k":[1,2]},"name":"bob","name":"bob2"}]}`
	buf := []byte(src1)
	sBuf := string(buf)
	var gotCopy, gotZC containerAll
	if _, _, err := DecodeOne(sBuf, (1<<_F_validate_string)|(1<<_F_copy_string), &gotCopy); err != nil {
		t.Fatalf("DecodeOne CopyString: %v", err)
	}
	if _, _, err := DecodeOne(sBuf, 0, &gotZC); err != nil {
		t.Fatalf("DecodeOne zero-copy: %v", err)
	}
	if !reflect.DeepEqual(gotCopy, gotZC) {
		t.Fatalf("CopyString vs zero-copy mismatch: %+v vs %+v", gotCopy, gotZC)
	}
	want1 := containerAll{
		I:    []int{-1, 2},
		I64:  []int64{-99, 100},
		I32:  []int32{7, -8},
		U:    []uint{1, 2},
		U64:  []uint64{3, 4},
		U32:  []uint32{5, 6},
		F64:  []float64{1.5, math.Copysign(0, -1)},
		F32:  []float32{2.5, 3.25},
		B:    []bool{true, false},
		S:    []string{"alpha", "beta", "gamma"},
		ArrI: [4]int32{10, 20, 0, 0},
		ArrS: [3]string{"x", "y", "z"},
		Auth: []author{{Name: "alice", Age: 30, Male: false}, {Name: "bob2", Age: 41}},
	}
	if !reflect.DeepEqual(gotCopy, want1) || !math.Signbit(gotCopy.F64[1]) {
		t.Fatalf("unexpected containerAll decode:\ngot:  %+v\nwant: %+v", gotCopy, want1)
	}

	// CopyString must detach backing memory from bMut, whereas zero-copy borrows.
	bMut := []byte(`{"s":["alpha","beta"]}`)
	sView := unsafe.String(&bMut[0], len(bMut))
	var detached, borrowed containerAll
	if _, _, err := DecodeOne(sView, 1<<_F_copy_string, &detached); err != nil {
		t.Fatalf("DecodeOne CopyString mutable: %v", err)
	}
	if _, _, err := DecodeOne(sView, 0, &borrowed); err != nil {
		t.Fatalf("DecodeOne zero-copy mutable: %v", err)
	}
	copy(bMut[7:12], "ZZZZZ")
	if detached.S[0] != "alpha" {
		t.Fatalf("expected CopyString slice element to stay detached, got %q", detached.S[0])
	}
	if borrowed.S[0] != "ZZZZZ" {
		t.Fatalf("expected zero-copy slice element to alias source, got %q", borrowed.S[0])
	}

	// 2. Fixed array partial overwrite + null no-op + empty/null struct slice.
	reuseArr := containerAll{
		ArrI: [4]int32{91, 92, 93, 94},
		ArrS: [3]string{"old0", "old1", "old2"},
	}
	if _, _, err := DecodeOne(`{"arri":[5],"arrs":null,"authors":[]}`, 0, &reuseArr); err != nil {
		t.Fatalf("DecodeOne array/slice edge: %v", err)
	}
	if reuseArr.ArrI != [4]int32{5, 0, 0, 0} || reuseArr.ArrS != [3]string{"old0", "old1", "old2"} {
		t.Fatalf("unexpected fixed array reuse/null result: arri=%v arrs=%v", reuseArr.ArrI, reuseArr.ArrS)
	}
	if reuseArr.Auth == nil || len(reuseArr.Auth) != 0 {
		t.Fatalf("expected non-nil empty authors slice, got %#v", reuseArr.Auth)
	}
	if _, _, err := DecodeOne(`{"authors":null}`, 0, &reuseArr); err != nil {
		t.Fatalf("DecodeOne authors null: %v", err)
	}
	if reuseArr.Auth != nil {
		t.Fatalf("expected authors=nil after null, got %#v", reuseArr.Auth)
	}

	// DisallowUnknownFields on []Author falls back cleanly and rejects unknown key.
	var guardDis containerAll
	if _, _, err := DecodeOne(`{"authors":[{"name":"x","extra":1}]}`, uint64(OptionDisableUnknown), &guardDis); err == nil {
		t.Fatalf("expected DisallowUnknownFields error inside []Author")
	}

	// 3. Slice reuse: shrink leaves tail elements untouched; [] allocates a new empty slice
	// without mutating existing backing aliases; null sets nil without mutating existing backing aliases.
	reused := containerAll{
		S:    make([]string, 3, 5),
		Auth: make([]author, 3, 4),
	}
	reused.S[0], reused.S[1], reused.S[2] = "s0", "s1", "s2"
	reused.Auth[0] = author{Name: "a0", Age: 1, Male: true}
	reused.Auth[1] = author{Name: "a1", Age: 2, Male: true}
	reused.Auth[2] = author{Name: "a2", Age: 3, Male: false}
	sBack := reused.S[:5]
	authBack := reused.Auth[:4]

	if _, _, err := DecodeOne(`{"s":["only"],"authors":[{"age":99}]}`, 0, &reused); err != nil {
		t.Fatalf("DecodeOne shrink reuse: %v", err)
	}
	if !reflect.DeepEqual(reused.S, []string{"only"}) || cap(reused.S) != 5 {
		t.Fatalf("unexpected reused.S after shrink: %#v (cap=%d)", reused.S, cap(reused.S))
	}
	if sBack[1] != "s1" || sBack[2] != "s2" {
		t.Fatalf("expected backing tail strings preserved, got %#v", sBack)
	}
	if len(reused.Auth) != 1 || cap(reused.Auth) != 4 || reused.Auth[0].Name != "a0" || reused.Auth[0].Age != 99 || !reused.Auth[0].Male {
		t.Fatalf("unexpected reused.Auth merge/shrink: %+v (cap=%d)", reused.Auth, cap(reused.Auth))
	}
	if authBack[1] != (author{Name: "a1", Age: 2, Male: true}) || authBack[2] != (author{Name: "a2", Age: 3, Male: false}) {
		t.Fatalf("expected backing []Author tail preserved, got %+v", authBack)
	}
	if _, _, err := DecodeOne(`{"s":[]}`, 0, &reused); err != nil {
		t.Fatalf("DecodeOne empty slice reuse: %v", err)
	}
	if reused.S == nil || len(reused.S) != 0 || cap(reused.S) != 0 || sBack[0] != "only" {
		t.Fatalf("expected fresh empty slice without touching backing alias on []: len=%d cap=%d s0=%q", len(reused.S), cap(reused.S), sBack[0])
	}
	if _, _, err := DecodeOne(`{"authors":[]}`, 0, &reused); err != nil {
		t.Fatalf("DecodeOne empty authors reuse: %v", err)
	}
	if reused.Auth == nil || len(reused.Auth) != 0 || cap(reused.Auth) != 0 || authBack[0].Age != 99 {
		t.Fatalf("expected fresh empty authors without touching backing alias on []: len=%d cap=%d a0=%+v", len(reused.Auth), cap(reused.Auth), authBack[0])
	}
	if _, _, err := DecodeOne(`{"s":null}`, 0, &reused); err != nil {
		t.Fatalf("DecodeOne null slice reuse: %v", err)
	}
	if reused.S != nil {
		t.Fatalf("expected s=nil after null, got %#v", reused.S)
	}

	// 4. Scalar null elements stay on direct fast path; atomic bailout on threshold exceed / escaped string / overflow / trailing error.
	sentinel := containerAll{
		I64:  []int64{999},
		S:    []string{"keep"},
		ArrI: [4]int32{1, 2, 3, 4},
		Auth: []author{{Name: "keep", Age: 7}},
	}
	// Element count > flatMaxElemPool (65 ints) falls back cleanly to standard decoder (succeeds, accurate result).
	elems65 := strings.Repeat("1,", 64) + "2"
	var gotBig containerAll
	if _, _, err := DecodeOne(`{"i64":[`+elems65+`]}`, 0, &gotBig); err != nil || len(gotBig.I64) != 65 || gotBig.I64[64] != 2 {
		t.Fatalf("expected fallback success on 65 ints, got err=%v len=%d", err, len(gotBig.I64))
	}
	// []Author count > flatMaxStructMasks (17 objects) falls back cleanly.
	auth17 := strings.Repeat(`{"name":"a"},`, 16) + `{"name":"last"}`
	gotBig = containerAll{}
	if _, _, err := DecodeOne(`{"authors":[`+auth17+`]}`, 0, &gotBig); err != nil || len(gotBig.Auth) != 17 || gotBig.Auth[16].Name != "last" {
		t.Fatalf("expected fallback success on 17 authors, got err=%v len=%d", err, len(gotBig.Auth))
	}
	// Scalar slices & arrays containing null elements decode accurately.
	var gotNullElem containerAll
	nullElemJSON := `{"i64":[1,null,3],"s":["a",null,"c"],"b":[true,null],"f64":[1.5,null],"arri":[10,null,30],"arrs":[null,"mid"]}`
	if _, _, err := DecodeOne(nullElemJSON, 1<<_F_copy_string, &gotNullElem); err != nil ||
		!reflect.DeepEqual(gotNullElem.I64, []int64{1, 0, 3}) ||
		!reflect.DeepEqual(gotNullElem.S, []string{"a", "", "c"}) ||
		!reflect.DeepEqual(gotNullElem.B, []bool{true, false}) ||
		!reflect.DeepEqual(gotNullElem.F64, []float64{1.5, 0}) ||
		gotNullElem.ArrI != [4]int32{10, 0, 30, 0} ||
		gotNullElem.ArrS != [3]string{"", "mid", ""} {
		t.Fatalf("unexpected null-element decode (err=%v): %+v", err, gotNullElem)
	}
	// Escaped string in slice decodes cleanly.
	var gotEsc containerAll
	if _, _, err := DecodeOne(`{"s":["a\nb"]}`, 0, &gotEsc); err != nil || !reflect.DeepEqual(gotEsc.S, []string{"a\nb"}) {
		t.Fatalf("expected escaped slice string decode, got err=%v vals=%#v", err, gotEsc.S)
	}
	// Overflow and syntax errors: syntax errors leave caller struct untouched; range overflow matches encoding/json sequential materialization.
	syntaxBadInputs := []string{
		`{"s":["mutated"],"i64":[1,2],"arri":[9],}`,
		`{"s":["mutated"],"authors":[{"name":"x"}],"i64":[1,2] bad}`,
	}
	for _, bad := range syntaxBadInputs {
		cp := containerAll{
			I64:  append([]int64(nil), sentinel.I64...),
			S:    append([]string(nil), sentinel.S...),
			ArrI: sentinel.ArrI,
			Auth: append([]author(nil), sentinel.Auth...),
		}
		if _, _, err := DecodeOne(bad, 0, &cp); err == nil {
			t.Fatalf("expected syntax error on %s", bad)
		}
		if !reflect.DeepEqual(cp, sentinel) {
			t.Fatalf("syntax error mutated caller struct on %q:\ngot:  %+v\nwant: %+v", bad, cp, sentinel)
		}
	}
	overflowInput := `{"s":["mutated"],"i32":[2147483648]}`
	cpGot := containerAll{
		I64:  append([]int64(nil), sentinel.I64...),
		S:    append([]string(nil), sentinel.S...),
		ArrI: sentinel.ArrI,
		Auth: append([]author(nil), sentinel.Auth...),
	}
	cpStd := containerAll{
		I64:  append([]int64(nil), sentinel.I64...),
		S:    append([]string(nil), sentinel.S...),
		ArrI: sentinel.ArrI,
		Auth: append([]author(nil), sentinel.Auth...),
	}
	_, _, errGotOvf := DecodeOne(overflowInput, 1<<_F_copy_string, &cpGot)
	errStdOvf := json.Unmarshal([]byte(overflowInput), &cpStd)
	if errGotOvf == nil || errStdOvf == nil || !reflect.DeepEqual(cpGot, cpStd) {
		t.Fatalf("overflow state mismatch vs stdlib: errGot=%v errStd=%v\ngot: %+v\nstd: %+v", errGotOvf, errStdOvf, cpGot, cpStd)
	}
	trailingBadUTF8 := "{\"s\":[\"mutated\"]} \xff"
	cpTrail := containerAll{
		I64:  append([]int64(nil), sentinel.I64...),
		S:    append([]string(nil), sentinel.S...),
		ArrI: sentinel.ArrI,
		Auth: append([]author(nil), sentinel.Auth...),
	}
	sTrail, endTrail, errTrail := DecodeOne(trailingBadUTF8, 1<<_F_validate_string, &cpTrail)
	if checkSingleDocEnd(sTrail, endTrail, errTrail) == nil {
		t.Fatalf("expected trailing invalid UTF-8 check failure on %q", trailingBadUTF8)
	}

	// 5. Verify benchBook layout decodes cleanly.
	type benchAuthor struct {
		Name string `json:"name"`
		Age  int    `json:"age"`
		Male bool   `json:"male"`
	}
	type benchBook struct {
		BookId  int64         `json:"book_id"`
		BookIds []int64       `json:"book_ids"`
		Title   string        `json:"title"`
		Titles  []string      `json:"titles"`
		Price   float64       `json:"price"`
		Prices  []float64     `json:"prices"`
		Hot     bool          `json:"hot"`
		Hots    []bool        `json:"hots"`
		Author  benchAuthor   `json:"author"`
		Authors []benchAuthor `json:"authors"`
		Weights []int64       `json:"weights"`
	}
	bookJSON := `{"book_id":123,"book_ids":[1,2,3],"title":"Go Programming","titles":["a","b"],"price":49.5,"prices":[1.1,2.2],"hot":true,"hots":[true,false],"author":{"name":"Alice","age":30,"male":false},"authors":[{"name":"Bob","age":25,"male":true}],"weights":[10,20,30]}`
	var gotBook benchBook
	if _, _, err := DecodeOne(bookJSON, 1<<_F_copy_string, &gotBook); err != nil {
		t.Fatalf("DecodeOne benchBook: %v", err)
	}
	if gotBook.BookId != 123 || len(gotBook.Authors) != 1 || gotBook.Authors[0].Name != "Bob" {
		t.Fatalf("unexpected benchBook result: %+v", gotBook)
	}
}

func TestFlatContainersSliceAndNullParity(t *testing.T) {
	type item struct {
		Name string `json:"name"`
		Age  int64  `json:"age"`
		Male bool   `json:"male"`
	}
	type containerBase struct {
		I    []int     `json:"i"`
		I64  []int64   `json:"i64"`
		U64  []uint64  `json:"u64"`
		F64  []float64 `json:"f64"`
		B    []bool    `json:"b"`
		S    []string  `json:"s"`
		ArrI [4]int32  `json:"arri"`
		ArrS [3]string `json:"arrs"`
		Auth []item    `json:"authors"`
	}
	type containerTapeOnly struct {
		containerBase
		ForceTape map[string]int `json:"_force_tape"`
	}

	var b0 containerBase
	if _, _, _, _, err := unpackAndCompileRoot(&b0); err != nil {
		t.Fatalf("unpackAndCompileRoot containerBase: %v", err)
	}
	var t0 containerTapeOnly
	if _, _, _, _, err := unpackAndCompileRoot(&t0); err != nil {
		t.Fatalf("unpackAndCompileRoot containerTapeOnly: %v", err)
	}

	type prefillAliases struct {
		base     containerBase
		i64Back  []int64
		sBack    []string
		authBack []item
	}
	makePrefilled := func(initLen, initCap int) prefillAliases {
		i64Buf := make([]int64, initCap)
		sBuf := make([]string, initCap)
		authBuf := make([]item, initCap)
		iBuf := make([]int, initCap)
		u64Buf := make([]uint64, initCap)
		f64Buf := make([]float64, initCap)
		bBuf := make([]bool, initCap)
		for k := 0; k < initCap; k++ {
			iBuf[k] = 100 + k
			i64Buf[k] = int64(200 + k)
			u64Buf[k] = uint64(300 + k)
			f64Buf[k] = float64(400 + k)
			bBuf[k] = k%2 == 0
			sBuf[k] = fmt.Sprintf("init-%d", k)
			authBuf[k] = item{Name: fmt.Sprintf("n%d", k), Age: int64(10 + k), Male: k%2 == 0}
		}
		return prefillAliases{
			base: containerBase{
				I:    iBuf[:initLen:initCap],
				I64:  i64Buf[:initLen:initCap],
				U64:  u64Buf[:initLen:initCap],
				F64:  f64Buf[:initLen:initCap],
				B:    bBuf[:initLen:initCap],
				S:    sBuf[:initLen:initCap],
				ArrI: [4]int32{10, 20, 30, 40},
				ArrS: [3]string{"a0", "a1", "a2"},
				Auth: authBuf[:initLen:initCap],
			},
			i64Back:  i64Buf,
			sBack:    sBuf,
			authBack: authBuf,
		}
	}

	cases := []struct {
		name    string
		initLen int
		initCap int
		input   string
	}{
		{
			name:    "empty_slices",
			initLen: 2,
			initCap: 4,
			input:   `{"i":[],"i64":[],"u64":[],"f64":[],"b":[],"s":[],"authors":[]}`,
		},
		{
			name:    "shrink",
			initLen: 3,
			initCap: 5,
			input:   `{"i64":[7],"s":["only"],"authors":[{"age":99}]}`,
		},
		{
			name:    "incap_extend",
			initLen: 1,
			initCap: 4,
			input:   `{"i64":[1,null,3],"s":["p",null,"q"],"authors":[{"age":88},{"male":true}]}`,
		},
		{
			name:    "grow",
			initLen: 2,
			initCap: 2,
			input:   `{"i64":[1,null,3,4],"s":["x",null,"z"],"authors":[{"age":11},{"male":true},{"name":"new"}]}`,
		},
		{
			name:    "null_then_slice",
			initLen: 2,
			initCap: 4,
			input:   `{"i":null,"i":[3],"i64":null,"i64":[],"s":null,"s":[null,"k"],"authors":null,"authors":[{"age":7}]}`,
		},
		{
			name:    "dup_key_null_then_slice",
			initLen: 2,
			initCap: 4,
			input:   `{"i":[1,2],"i":null,"i":[3],"i64":[1,null,9],"i64":null,"i64":[4],"s":["old"],"s":null,"s":[null,"k"],"authors":[{"name":"z"}],"authors":null,"authors":[{"age":7}]}`,
		},
		{
			name:    "dup_key_value_then_null",
			initLen: 2,
			initCap: 4,
			input:   `{"i64":[1,null],"i64":null,"s":["old",null],"s":null,"authors":[{"name":"z"}],"authors":null}`,
		},
		{
			name:    "null_then_value_then_null_then_value",
			initLen: 2,
			initCap: 4,
			input:   `{"i64":null,"i64":[1],"i64":null,"i64":[2],"s":null,"s":["a"],"s":null,"s":["b"],"authors":null,"authors":[{"name":"x"}],"authors":null,"authors":[{"age":9}]}`,
		},
		{
			name:    "elem_null_and_arrays",
			initLen: 3,
			initCap: 3,
			input:   `{"i":[null,5],"i64":[null,6,null],"u64":[11,null],"f64":[1.5,null],"b":[null,false],"s":[null,"kept"],"arri":[1,null],"arrs":[null,"mid","x","drop"]}`,
		},
		{
			name:    "array_excess_and_null_noop",
			initLen: 1,
			initCap: 1,
			input:   `{"arri":null,"arrs":[null,"b"]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, opts := range []uint64{0, 1 << _F_copy_string} {
				fast := makePrefilled(tc.initLen, tc.initCap)
				tape := makePrefilled(tc.initLen, tc.initCap)
				stdlib := makePrefilled(tc.initLen, tc.initCap)

				// 1. DecodeOne into containerBase.
				if _, _, err := DecodeOne(tc.input, opts, &fast.base); err != nil {
					t.Fatalf("opts=%#x DecodeOne fast: %v", opts, err)
				}

				// 2. DecodeOne into containerTapeOnly (embedded struct + map).
				tapeDst := containerTapeOnly{containerBase: tape.base}
				if _, _, err := DecodeOne(tc.input, opts, &tapeDst); err != nil {
					t.Fatalf("opts=%#x DecodeOne tape: %v", opts, err)
				}
				tape.base = tapeDst.containerBase

				// 3. encoding/json.
				if err := json.Unmarshal([]byte(tc.input), &stdlib.base); err != nil {
					t.Fatalf("encoding/json: %v", err)
				}

				if !reflect.DeepEqual(fast.base, tape.base) || !reflect.DeepEqual(fast.base, stdlib.base) {
					t.Fatalf("opts=%#x fast vs tape vs stdlib mismatch:\nfast:   %#v\ntape:   %#v\nstdlib: %#v", opts, fast.base, tape.base, stdlib.base)
				}
				if !reflect.DeepEqual(fast.i64Back, tape.i64Back) {
					t.Fatalf("opts=%#x i64 backing alias fast vs tape mismatch:\nfast: %#v\ntape: %#v", opts, fast.i64Back, tape.i64Back)
				}
				if !reflect.DeepEqual(fast.sBack, tape.sBack) {
					t.Fatalf("opts=%#x s backing alias fast vs tape mismatch:\nfast: %#v\ntape: %#v", opts, fast.sBack, tape.sBack)
				}
				if !reflect.DeepEqual(fast.authBack, tape.authBack) {
					t.Fatalf("opts=%#x auth backing alias fast vs tape mismatch:\nfast: %#v\ntape: %#v", opts, fast.authBack, tape.authBack)
				}
				if tc.name != "grow" {
					if !reflect.DeepEqual(fast.i64Back, stdlib.i64Back) || !reflect.DeepEqual(fast.sBack, stdlib.sBack) || !reflect.DeepEqual(fast.authBack, stdlib.authBack) {
						t.Fatalf("opts=%#x backing alias vs stdlib mismatch:\nfast:   i64=%#v s=%#v auth=%#v\nstdlib: i64=%#v s=%#v auth=%#v",
							opts, fast.i64Back, fast.sBack, fast.authBack, stdlib.i64Back, stdlib.sBack, stdlib.authBack)
					}
				}
			}
		})
	}
}

func TestFlatLongFieldKeyFastMatchParity(t *testing.T) {
	type longRoot struct {
		Short              int64  `json:"id"`
		Exact14            string `json:"exact_14_bytes"`
		Exact15            int64  `json:"exact_15_bytess"`
		CreatedAtTimestamp int64  `json:"created_at_timestamp"`
		UserDisplayName    string `json:"user_display_name"`
	}
	type longNested struct {
		CreatedAtTimestamp int64    `json:"created_at_timestamp"`
		Child              longRoot `json:"nested_long_child_struct"`
	}
	type longItem struct {
		UserDisplayName    string `json:"user_display_name"`
		CreatedAtTimestamp int64  `json:"created_at_timestamp"`
	}
	type longContainer struct {
		CreatedAtTimestamp int64      `json:"created_at_timestamp"`
		TagIDs             []int64    `json:"subscriber_account_ids"`
		Items              []longItem `json:"detailed_audit_items"`
	}
	type longContainerTapeOnly struct {
		longContainer
		ForceTape map[string]int `json:"_force_tape"`
	}

	rootInputs := []string{
		`{"id":7,"exact_14_bytes":"fourteen_chars","exact_15_bytess":15,"created_at_timestamp":1700000001,"user_display_name":"Alice"}`,
		`{"id":8,"created_at_timestamz":999,"created_at_timestamp" : 1700000002,"user_display_name":"Bob","exact_15_bytess":16,"exact_14_bytes":"ok"}`,
	}
	for _, js := range rootInputs {
		for _, opts := range []uint64{0, 1 << _F_copy_string, uint64(consts.OptionCaseSensitive)} {
			var gotFull, want longRoot
			if _, _, err := DecodeOne(js, opts, &gotFull); err != nil {
				t.Fatalf("DecodeOne root(%s, %#x): %v", js, opts, err)
			}
			if err := json.Unmarshal([]byte(js), &want); err != nil {
				t.Fatalf("stdlib: %v", err)
			}
			if gotFull != want {
				t.Fatalf("root mismatch opts=%#x:\nfull: %+v\nwant: %+v", opts, gotFull, want)
			}
		}
	}

	nestedJS := `{"created_at_timestamp":123,"nested_long_child_struct":{"id":9,"exact_14_bytes":"14","exact_15_bytess":15,"created_at_timestamp":456,"user_display_name":"Nested"}}`
	var nGot, nWant longNested
	if _, _, err := DecodeOne(nestedJS, 1<<_F_copy_string, &nGot); err != nil {
		t.Fatalf("DecodeOne nested failed: %v", err)
	}
	if err := json.Unmarshal([]byte(nestedJS), &nWant); err != nil {
		t.Fatalf("stdlib nested: %v", err)
	}
	if nGot != nWant {
		t.Fatalf("nested mismatch:\ngot:  %+v\nwant: %+v", nGot, nWant)
	}

	contJS := `{"created_at_timestamp":10,"subscriber_account_ids":[1,2,3],"detailed_audit_items":[{"user_display_name":"U1","created_at_timestamp":101},{"created_at_timestamp":102,"user_display_name":"U2"}]}`
	for _, opts := range []uint64{0, 1 << _F_copy_string, uint64(consts.OptionCaseSensitive) | (1 << _F_copy_string)} {
		var cFull, cWant longContainer
		var cTape longContainerTapeOnly
		if _, _, err := DecodeOne(contJS, opts, &cFull); err != nil {
			t.Fatalf("DecodeOne container opts=%#x: %v", opts, err)
		}
		if _, _, err := DecodeOne(contJS, opts, &cTape); err != nil {
			t.Fatalf("DecodeOne tape opts=%#x: %v", opts, err)
		}
		if err := json.Unmarshal([]byte(contJS), &cWant); err != nil {
			t.Fatalf("stdlib container: %v", err)
		}
		if !reflect.DeepEqual(cFull, cWant) || !reflect.DeepEqual(cTape.longContainer, cWant) {
			t.Fatalf("container mismatch opts=%#x:\nfull: %+v\ntape: %+v\nwant: %+v",
				opts, cFull, cTape.longContainer, cWant)
		}
	}
}

func TestFlatDirectStreamingOver1MiBBuffer(t *testing.T) {
	type streamItem struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	const oneMiB = 1 << 20
	line := `{"id":42,"name":"ndjson-record"}` + "\n"
	reps := (oneMiB / len(line)) + 128
	stream := strings.Repeat(line, reps)
	if len(stream) <= oneMiB {
		t.Fatalf("expected stream > %d bytes, got %d", oneMiB, len(stream))
	}

	// Verify DecodeWithSession advances cleanly across multiple records in a >1MiB stream.
	pos := 0
	var sess *InputSession
	for idx := 0; idx < 5; idx++ {
		var got streamItem
		if err := DecodeWithSession(&stream, &pos, 0, &got, &sess); err != nil {
			t.Fatalf("DecodeWithSession #%d failed: %v", idx, err)
		}
		if got.ID != 42 || got.Name != "ndjson-record" {
			t.Fatalf("DecodeWithSession #%d got %+v", idx, got)
		}
	}
}

func TestFlatDirect20DigitUint64(t *testing.T) {
	type u64Holder struct {
		V   uint64   `json:"v"`
		Arr []uint64 `json:"arr"`
	}
	var dst u64Holder
	doc := `{"v":18446744073709551615,"arr":[10000000000000000000,18446744073709551615]}`
	_, endPos, err := DecodeOne(doc, 0, &dst)
	if err != nil || endPos != len(doc) {
		t.Fatalf("expected 20-digit uint64 to decode cleanly, err=%v endPos=%d", err, endPos)
	}
	if dst.V != math.MaxUint64 || len(dst.Arr) != 2 || dst.Arr[0] != 10000000000000000000 || dst.Arr[1] != math.MaxUint64 {
		t.Fatalf("unexpected decoded u64Holder: %+v", dst)
	}

	overflowDoc := `{"v":18446744073709551616}`
	var out u64Holder
	if _, _, err := DecodeOne(overflowDoc, 0, &out); err == nil {
		t.Fatalf("expected DecodeOne error on uint64 overflow")
	}
}
