//go:build riscv64 && go1.21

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

package issue_test

import (
	"bytes"
	"encoding"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/decoder"
)

func checkNativeDecodeEntries(t *testing.T, check func(*testing.T, func(string, any) error)) {
	t.Helper()
	if sonic.APIKind != sonic.UseSonicJSON {
		t.Skip("native decoder semantics")
	}
	entries := []struct {
		name   string
		decode func(string, any) error
	}{
		{"string", sonic.ConfigDefault.UnmarshalFromString},
		{"bytes", func(raw string, dst any) error { return sonic.ConfigDefault.Unmarshal([]byte(raw), dst) }},
		{"stream", func(raw string, dst any) error {
			return sonic.ConfigDefault.NewDecoder(strings.NewReader(raw)).Decode(dst)
		}},
		{"long", func(raw string, dst any) error {
			return sonic.ConfigDefault.UnmarshalFromString(strings.Repeat(" ", 512)+raw, dst)
		}},
		{"use-number", sonic.Config{UseNumber: true}.Froze().UnmarshalFromString},
	}
	for _, entry := range entries {
		t.Run(entry.name, func(t *testing.T) { check(t, entry.decode) })
	}
}

func TestNativeBase64Error(t *testing.T) {
	if sonic.APIKind != sonic.UseSonicJSON {
		t.Skip("Sonic native destination semantics")
	}
	type message struct{ Bytes []byte }
	const data = `{"Bytes":"YWJjZA=!"}`
	_, want := base64.StdEncoding.DecodeString("YWJjZA=!")
	for name, decode := range map[string]func(*message) error{
		"bytes":  func(v *message) error { return sonic.Unmarshal([]byte(data), v) },
		"string": func(v *message) error { return sonic.ConfigStd.UnmarshalFromString(data, v) },
		"multi": func(v *message) error {
			d := decoder.NewDecoder("{} " + data)
			if err := d.Decode(&message{}); err != nil {
				return err
			}
			return d.Decode(v)
		},
		"stream": func(v *message) error { return sonic.ConfigStd.NewDecoder(strings.NewReader(data)).Decode(v) },
	} {
		t.Run(name, func(t *testing.T) {
			v := message{Bytes: []byte("old")}
			err := decode(&v)
			var corrupt base64.CorruptInputError
			if !errors.As(err, &corrupt) || corrupt != want || v.Bytes != nil {
				t.Fatalf("decode: err=%T %v, want %v; bytes=%v", err, err, want, v.Bytes)
			}
		})
	}
}

func TestDecoderAlignmentByteNegativeZero(t *testing.T) {
	type record struct{ Bytes []byte }
	checkNativeDecodeEntries(t, func(t *testing.T, decode func(string, any) error) {
		b := []byte{7, 8, 9}
		if err := decode(`[0,-0,255]`, &b); err == nil || !bytes.Equal(b, []byte{0, 8, 255}) {
			t.Fatalf("root: %v, %v", b, err)
		}
		dst := record{[]byte{12, 13}}
		if err := decode(`{"Bytes":[-0,255]}`, &dst); err == nil || !bytes.Equal(dst.Bytes, []byte{12, 255}) {
			t.Fatalf("field: %v, %v", dst, err)
		}
		if err := decode(`"AAc="`, &b); err != nil || !bytes.Equal(b, []byte{0, 7}) {
			t.Fatalf("base64: %v, %v", b, err)
		}
	})
}

func TestDecoderAlignmentEmbeddedNull(t *testing.T) {
	type Base struct{ Alias *string }
	type Mid struct{ *Base }
	type Record struct {
		*Mid
		Key int
	}
	checkNativeDecodeEntries(t, func(t *testing.T, decode func(string, any) error) {
		s := "old"
		base := &Base{Alias: &s}
		dst := Record{Mid: &Mid{base}}
		if err := decode(`{"Alias":null,"Key":7}`, &dst); err != nil || dst.Base != base || dst.Alias != nil || dst.Key != 7 {
			t.Fatalf("populated: %+v, %v", dst, err)
		}
		for _, dst := range []Record{{}, {Mid: &Mid{}}} {
			if err := decode(`{"Alias":null,"Key":7}`, &dst); err != nil || dst.Mid == nil || dst.Base == nil || dst.Alias != nil || dst.Key != 7 {
				t.Fatalf("promoted null: %+v, %v", dst, err)
			}
		}
		dst = Record{}
		if err := decode(`{"Key":7}`, &dst); err != nil || dst.Mid != nil || dst.Key != 7 {
			t.Fatalf("absent: %+v, %v", dst, err)
		}
		// The native decoder also follows unexported anonymous pointers
		// when resolving an explicitly present, exported leaf.
		type hiddenBase struct{ Alias *string }
		type hiddenMid struct{ *hiddenBase }
		var private struct {
			*hiddenMid
			Key int
		}
		if err := decode(`{"Alias":null,"Key":7}`, &private); err != nil || private.hiddenMid == nil || private.hiddenBase == nil || private.Alias != nil || private.Key != 7 {
			t.Fatalf("unexported path: %+v, %v", private, err)
		}
		if err := decode(`{"Alias":"new"}`, &dst); err != nil || dst.Base == nil || dst.Alias == nil || *dst.Alias != "new" {
			t.Fatalf("non-null: %+v, %v", dst, err)
		}
	})
}

func TestDecoderAlignmentIntegerMapKeys(t *testing.T) {
	checkNativeDecodeEntries(t, func(t *testing.T, decode func(string, any) error) {
		const raw = `{"0":"first","null":"second","2":"third"}`
		var m map[int]string
		if err := decode(raw, &m); err == nil || len(m) != 2 || m[0] != "first" || m[2] != "third" {
			t.Fatalf("int: %#v, %v", m, err)
		}
		type id uint32
		var ids map[id]string
		if err := decode(raw, &ids); err == nil || len(ids) != 2 || ids[0] != "first" || ids[2] != "third" {
			t.Fatalf("uint32: %#v, %v", ids, err)
		}
		var strings map[string]string
		if err := decode(raw, &strings); err != nil || strings["null"] != "second" {
			t.Fatalf("string: %#v, %v", strings, err)
		}
		var fields struct {
			N int `json:",string"`
		}
		fields.N = 6
		if err := decode(`{"N":"null"}`, &fields); err != nil || fields.N != 6 {
			t.Fatalf("quoted int: %+v, %v", fields, err)
		}
	})
}

func TestDecoderAlignmentNumberLiteral(t *testing.T) {
	type row struct {
		N json.Number
		T json.Number `json:",string"`
	}
	checkNativeDecodeEntries(t, func(t *testing.T, decode func(string, any) error) {
		for _, field := range []string{"N", "T"} {
			for _, bad := range []string{`"00"`, `"1e+"`, `"1."`, `"+3"`, `"1+2"`, `""`, `"\u0031"`, `"\"125\""`} {
				dst := row{"7", "7"}
				if err := decode(`{"`+field+`":`+bad+"}", &dst); err == nil || dst != (row{"7", "7"}) {
					t.Fatalf("%s %s: %+v, %v", field, bad, dst, err)
				}
			}
		}
		dst := row{"7", "7"}
		if err := decode(`{"N":"1.25e+2","T":"-0"}`, &dst); err != nil || dst != (row{"1.25e+2", "-0"}) {
			t.Fatalf("valid: %+v, %v", dst, err)
		}
		if err := decode(`{"T":"null","N":null}`, &dst); err != nil || dst != (row{"1.25e+2", "-0"}) {
			t.Fatalf("null: %+v, %v", dst, err)
		}
		if err := decode(`{"N":"null"}`, &dst); err == nil {
			t.Fatal("untagged Number accepted the null string")
		}
	})
}

func TestDecoderAlignmentNumberMapKey(t *testing.T) {
	checkNativeDecodeEntries(t, func(t *testing.T, decode func(string, any) error) {
		var m map[json.Number]int
		if err := decode(`{"abc":1,"\u0031":2,"":3}`, &m); err != nil || len(m) != 3 || m["abc"] != 1 || m["1"] != 2 || m[""] != 3 {
			t.Fatalf("%v: %v", m, err)
		}
	})
}

type alignmentQuoted string

func (s *alignmentQuoted) UnmarshalText(b []byte) error {
	*s = alignmentQuoted("callback:" + string(b))
	return nil
}

func TestDecoderAlignmentQuotedText(t *testing.T) {
	type record struct {
		F alignmentQuoted  `json:",string"`
		P *alignmentQuoted `json:",string"`
		N int
	}
	checkNativeDecodeEntries(t, func(t *testing.T, decode func(string, any) error) {
		for _, tc := range []struct {
			raw, want string
			ptr       bool
		}{
			{`{"N":7}`, "old", false},
			{`{"F":"\"hi\"","P":"\"hi\"","N":7}`, "hi", true},
			{`{"F":null,"P":null,"N":7}`, "old", false},
		} {
			dst := record{F: "old"}
			if err := decode(tc.raw, &dst); err != nil || string(dst.F) != tc.want || (dst.P != nil) != tc.ptr || (tc.ptr && string(*dst.P) != "hi") || dst.N != 7 {
				t.Fatalf("%s: %+v, %v", tc.raw, dst, err)
			}
		}
		var plain alignmentQuoted
		if err := decode(`"hi"`, &plain); err != nil || plain != "callback:hi" {
			t.Fatalf("untagged method: %q, %v", plain, err)
		}
	})
}

func TestDecoderAlignmentSliceGrowth(t *testing.T) {
	checkNativeDecodeEntries(t, func(t *testing.T, decode func(string, any) error) {
		dst := []int{7}[:0]
		if err := decode(`[null,2]`, &dst); err != nil || !reflect.DeepEqual(dst, []int{7, 2}) {
			t.Fatalf("integers: %v, %v", dst, err)
		}
		var fields struct{ Names []string }
		fields.Names = []string{"first", "hidden"}[:1]
		if err := decode(`{"Names":["new",null,"last"]}`, &fields); err != nil || !reflect.DeepEqual(fields.Names, []string{"new", "hidden", "last"}) {
			t.Fatalf("strings: %v, %v", fields.Names, err)
		}
		if err := decode(`[]`, &dst); err != nil || dst == nil || len(dst) != 0 {
			t.Fatalf("empty: %#v, %v", dst, err)
		}
	})
}

type alignmentTextOnly string

func (s *alignmentTextOnly) UnmarshalText(b []byte) error {
	*s = alignmentTextOnly("text:" + string(b))
	return nil
}

func TestDecoderAlignmentTextInterface(t *testing.T) {
	type holder struct{ Amount encoding.TextUnmarshaler }
	checkNativeDecodeEntries(t, func(t *testing.T, decode func(string, any) error) {
		n := big.NewInt(1)
		h := holder{n}
		if err := decode(`{"Amount":1250}`, &h); err != nil || h.Amount != n || n.String() != "1250" {
			t.Fatalf("JSON method: %v, %v", h.Amount, err)
		}
		var s alignmentTextOnly
		h.Amount = &s
		if err := decode(`{"Amount":"ok"}`, &h); err != nil || s != "text:ok" {
			t.Fatalf("text method: %q, %v", s, err)
		}
		h.Amount = n
		if err := decode(`{"Amount":null}`, &h); err != nil || h.Amount != nil {
			t.Fatalf("null: %v, %v", h.Amount, err)
		}
	})
}

var alignmentKeyRejected = errors.New("key is disabled")

type alignmentKey string

func (k *alignmentKey) UnmarshalText(b []byte) error {
	if string(b) == "disabled" {
		return alignmentKeyRejected
	}
	*k = alignmentKey(b)
	return nil
}

func TestDecoderAlignmentTextKeyError(t *testing.T) {
	checkNativeDecodeEntries(t, func(t *testing.T, decode func(string, any) error) {
		const raw = `{"first":1,"disabled":2,"last":3}`
		var byValue map[alignmentKey]int
		if err := decode(raw, &byValue); err != alignmentKeyRejected || len(byValue) != 1 || byValue["first"] != 1 {
			t.Fatalf("value keys: %v, %v", byValue, err)
		}
		var byPtr map[*alignmentKey]int
		if err := decode(raw, &byPtr); err != alignmentKeyRejected || len(byPtr) != 1 {
			t.Fatalf("pointer keys: %v, %v", byPtr, err)
		}
		for k, v := range byPtr {
			if *k != "first" || v != 1 {
				t.Fatalf("unexpected entry %s=%d", *k, v)
			}
		}
		var ordinary map[int]int
		if err := decode(`{"x":1,"3":2}`, &ordinary); err == nil || ordinary[3] != 2 {
			t.Fatalf("ordinary int keys: %v, %v", ordinary, err)
		}
	})
}
