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

package vm

import (
	stdjson "encoding/json"
	"math"
	"reflect"
	"runtime"
	"sync"
	"testing"

	"github.com/bytedance/sonic/internal/riscv/encoder/alg"
	"github.com/bytedance/sonic/internal/riscv/encoder/vars"
	"github.com/bytedance/sonic/internal/riscv/rt"
)

type flatEmpty struct{}

type flatAllBools8 struct {
	A bool `json:"flag_a"`
	B bool `json:"flag_b"`
	C bool `json:"flag_c"`
	D bool `json:"flag_d"`
	E bool `json:"flag_e"`
	F bool `json:"flag_f"`
	G bool `json:"flag_g"`
	H bool `json:"flag_h"`
}

type flatSmall5 struct {
	ID     int32 `json:"id"`
	Code   int16 `json:"code"`
	Status uint8 `json:"status"`
	Active bool  `json:"active"`
	Retry  bool  `json:"retry"`
}

type flatAllIntTypes struct {
	I8  int8   `json:"i8"`
	U8  uint8  `json:"u8"`
	I16 int16  `json:"i16"`
	U16 uint16 `json:"u16"`
	I32 int32  `json:"i32"`
	U32 uint32 `json:"u32"`
	I64 int64  `json:"i64"`
	U64 uint64 `json:"u64"`
	Ok  bool   `json:"ok"`
}

type flatTelemetry6 struct {
	TS      int64 `json:"ts"`
	UID     int64 `json:"uid"`
	Code    int32 `json:"code"`
	Latency int32 `json:"latency"`
	OK      bool  `json:"ok"`
	Cached  bool  `json:"cached"`
}

type flatEightInt64 struct {
	C1 int64 `json:"c1"`
	C2 int64 `json:"c2"`
	C3 int64 `json:"c3"`
	C4 int64 `json:"c4"`
	C5 int64 `json:"c5"`
	C6 int64 `json:"c6"`
	C7 int64 `json:"c7"`
	C8 int64 `json:"c8"`
}

type flatInner struct {
	Port uint16 `json:"port"`
	TLS  bool   `json:"tls"`
}

type flatNested struct {
	ID    int32     `json:"id"`
	Net   flatInner `json:"net"`
	Ready bool      `json:"ready"`
}

type flatSingleU8 struct {
	X uint8 `json:"x"`
}

type flatSingleI8 struct {
	X int8 `json:"x"`
}

type flatSingleU16 struct {
	Port uint16 `json:"port"`
}

type flatSingleI16 struct {
	Status int16 `json:"status"`
}

type flatSingleI32 struct {
	LatencyMS int32 `json:"latency_ms_total"`
}

type flatSingleU32 struct {
	CounterVal uint32 `json:"counter_val_total"`
}

type flatWithIgnoredPtrs struct {
	OK      bool   `json:"ok"`
	Ignored []byte `json:"-"`
	hidden  []byte
}

type flatWithCustom struct {
	ID int32 `json:"id"`
}

func (f flatWithCustom) MarshalJSON() ([]byte, error) {
	return []byte(`{"id":999}`), nil
}

func encodeRootPooledBaseline(val interface{}, fv uint64) ([]byte, error) {
	rv := reflect.ValueOf(val)
	fv &^= (1 << alg.BitPointerValue)
	plan, err := getOrBuildRootPlan(rv.Type(), &fv)
	if err != nil {
		return nil, err
	}
	if plan.isDirectPtr && rv.UnsafePointer() == nil {
		return []byte{'n', 'u', 'l', 'l'}, nil
	}
	execCtx := vars.GetExecCtx()
	origBuf := execCtx.Buf[:0]
	execCtx.Buf = origBuf
	err = encodeWithRootPlan(&execCtx.Buf, rv, plan, nil, fv)
	if err != nil {
		vars.FreeExecCtx(execCtx, false)
		runtime.KeepAlive(val)
		return nil, err
	}
	runtime.KeepAlive(val)
	ret := rt.CloneBytesNoZero(execCtx.Buf)
	vars.FreeExecCtx(execCtx, false)
	return ret, nil
}

func TestDirectFlatStructBoundsAndParity(t *testing.T) {
	// 1. Verify exact compile-time min/max bounds against actual wire lengths on all integer/bool types.
	t.Run("ExactMinMaxBounds", func(t *testing.T) {
		var fv uint64
		plan, err := getOrBuildRootPlan(reflect.TypeOf((*flatAllIntTypes)(nil)), &fv)
		if err != nil {
			t.Fatal(err)
		}
		if !plan.hasDenseSpecs {
			t.Fatalf("expected denseSpecs for flatAllIntTypes")
		}
		minB, maxB, ok := computeFlatDirectBounds(plan.denseSpecs)
		if !ok {
			t.Fatalf("expected computeFlatDirectBounds ok=true")
		}
		minVal := flatAllIntTypes{Ok: true}
		maxVal := flatAllIntTypes{
			I8:  math.MinInt8,
			U8:  math.MaxUint8,
			I16: math.MinInt16,
			U16: math.MaxUint16,
			I32: math.MinInt32,
			U32: math.MaxUint32,
			I64: math.MinInt64,
			U64: math.MaxUint64,
			Ok:  false,
		}
		gotMin, err := stdjson.Marshal(&minVal)
		if err != nil {
			t.Fatal(err)
		}
		gotMax, err := stdjson.Marshal(&maxVal)
		if err != nil {
			t.Fatal(err)
		}
		if len(gotMin) != minB {
			t.Fatalf("minBytes=%d != len(%s)=%d", minB, gotMin, len(gotMin))
		}
		if len(gotMax) != maxB {
			t.Fatalf("maxBytes=%d != len(%s)=%d", maxB, gotMax, len(gotMax))
		}
		if plan.directCap != 0 {
			t.Fatalf("expected flatAllIntTypes (slack=%d) rejected by gate, got directCap=%d", maxB-minB, plan.directCap)
		}
	})

	// 2. Verify admission vs rejection under the 1.5x ratio and 64B slack gates.
	t.Run("AdmissionMatrix", func(t *testing.T) {
		admitted := []interface{}{
			(*flatEmpty)(nil),
			flatEmpty{},
			(*flatAllBools8)(nil),
			flatAllBools8{},
			(*flatSmall5)(nil),
			flatSmall5{},
			(*flatNested)(nil),
			flatNested{},
			(*flatSingleU8)(nil),
			(*flatSingleI8)(nil),
			(*flatSingleU16)(nil),
			(*flatSingleI16)(nil),
			(*flatSingleI32)(nil),
			(*flatSingleU32)(nil),
			flatWithIgnoredPtrs{},
		}
		for _, sample := range admitted {
			var fv uint64
			plan, err := getOrBuildRootPlan(reflect.TypeOf(sample), &fv)
			if err != nil {
				t.Fatalf("%T: %v", sample, err)
			}
			if plan.directCap <= 0 {
				t.Fatalf("expected %T to be admitted for directCap, got 0", sample)
			}
		}

		type withString struct {
			ID   int32  `json:"id"`
			Name string `json:"name"`
		}
		type withFloat struct {
			ID int32   `json:"id"`
			V  float64 `json:"v"`
		}
		type withOmit struct {
			ID int32 `json:"id,omitempty"`
		}
		type withQuote struct {
			ID int32 `json:"id,string"`
		}
		type withPtr struct {
			ID *int32 `json:"id"`
		}
		type withHTMLKey struct {
			ID int32 `json:"a<b>"`
		}
		type tinyInt64Pair struct {
			A int64 `json:"a"`
			B int64 `json:"b"`
		}
		type shortKeyI16 struct {
			X int16 `json:"x"` // [7, 12] -> 1.71x > 1.5x
		}

		rejected := []interface{}{
			(*flatTelemetry6)(nil), // [62, 122] -> 1.97x > 1.5x
			flatTelemetry6{},
			(*flatEightInt64)(nil),
			(*tinyInt64Pair)(nil),
			(*shortKeyI16)(nil),
			(*withString)(nil),
			(*withFloat)(nil),
			(*withOmit)(nil),
			(*withQuote)(nil),
			(*withPtr)(nil),
			(*withHTMLKey)(nil),
			(*flatWithCustom)(nil),
		}
		for _, sample := range rejected {
			var fv uint64
			plan, err := getOrBuildRootPlan(reflect.TypeOf(sample), &fv)
			if err != nil {
				t.Fatalf("%T: %v", sample, err)
			}
			if plan.directCap != 0 {
				t.Fatalf("expected %T to be rejected from directCap, got %d", sample, plan.directCap)
			}
		}
	})

	// 3. Verify byte-for-byte parity vs pooled baseline and stdlib across all options and boundary values.
	t.Run("ParityAllOptionsAndExtremes", func(t *testing.T) {
		var nilSmall *flatSmall5
		samples := []interface{}{
			nilSmall,
			&flatEmpty{},
			flatEmpty{},
			&flatAllBools8{A: true, C: true, E: true, G: true},
			flatAllBools8{B: true, D: true, F: true, H: true},
			&flatSmall5{ID: math.MinInt32, Code: math.MinInt16, Status: math.MaxUint8, Active: false, Retry: false},
			&flatSmall5{ID: 0, Code: 0, Status: 0, Active: true, Retry: true},
			flatSmall5{ID: 123456, Code: 200, Status: 1, Active: true, Retry: false},
			&flatNested{ID: -42, Net: flatInner{Port: 65535, TLS: true}, Ready: false},
			flatNested{ID: 7, Net: flatInner{Port: 80, TLS: false}, Ready: true},
			&flatSingleU8{X: math.MaxUint8},
			&flatSingleI8{X: math.MinInt8},
			&flatSingleU16{Port: math.MaxUint16},
			&flatSingleI16{Status: math.MinInt16},
			&flatSingleI32{LatencyMS: math.MinInt32},
			&flatSingleU32{CounterVal: math.MaxUint32},
			flatWithIgnoredPtrs{OK: true, Ignored: []byte("secret"), hidden: []byte("hidden")},
		}
		optSets := []uint64{
			0,
			1 << alg.BitEscapeHTML,
			1 << alg.BitValidateString,
			(1 << alg.BitEscapeHTML) | (1 << alg.BitValidateString) | (1 << alg.BitSortMapKeys) | (1 << alg.BitNoNullSliceOrMap),
			1 << alg.BitOnlyOmitNull,
		}
		for _, v := range samples {
			wantStd, err := stdjson.Marshal(v)
			if err != nil {
				t.Fatalf("stdjson %T: %v", v, err)
			}
			for _, fv := range optSets {
				gotDirect, ok, err := EncodeRoot(v, fv)
				if err != nil || !ok {
					t.Fatalf("EncodeRoot %T fv=%#x: ok=%v err=%v", v, fv, ok, err)
				}
				gotPooled, err := encodeRootPooledBaseline(v, fv)
				if err != nil {
					t.Fatalf("pooled %T fv=%#x: %v", v, fv, err)
				}
				if string(gotDirect) != string(wantStd) || string(gotDirect) != string(gotPooled) {
					t.Fatalf("%T fv=%#x mismatch:\n  direct: %s\n  pooled: %s\n  std:    %s",
						v, fv, gotDirect, gotPooled, wantStd)
				}
			}
		}
	})

	// 4. Verify exactly 1 allocation and zero slice growth across admitted pointer roots,
	// including narrow trailing integers that fall through to u64toaLarge / i64toaNeg.
	t.Run("SingleAllocNoGrowth", func(t *testing.T) {
		cases := []struct {
			name string
			val  interface{}
		}{
			{"single_u8_255", &flatSingleU8{X: math.MaxUint8}},
			{"single_i8_min", &flatSingleI8{X: math.MinInt8}},
			{"single_u16_max", &flatSingleU16{Port: math.MaxUint16}},
			{"single_i16_min", &flatSingleI16{Status: math.MinInt16}},
			{"single_i32_min", &flatSingleI32{LatencyMS: math.MinInt32}},
			{"single_u32_max", &flatSingleU32{CounterVal: math.MaxUint32}},
			{"all_bools8_false", &flatAllBools8{}},
			{"flat_small5_extremes", &flatSmall5{ID: math.MinInt32, Code: math.MinInt16, Status: math.MaxUint8}},
			{"flat_nested_extremes", &flatNested{ID: math.MinInt32, Net: flatInner{Port: math.MaxUint16}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, ok, err := EncodeRoot(tc.val, 0); err != nil || !ok {
					t.Fatalf("warmup failed: ok=%v err=%v", ok, err)
				}
				allocs := testing.AllocsPerRun(50, func() {
					out, ok, err := EncodeRoot(tc.val, 0)
					if err != nil || !ok || len(out) == 0 {
						t.Fatal("unexpected encode failure")
					}
				})
				if allocs != 1 {
					t.Fatalf("%s: expected exactly 1 alloc/op, got %v", tc.name, allocs)
				}
			})
		}
	})

	// 5. Verify value-passed structs clear the exact boxPool entry written by EncodeRoot
	// before returning it to the pool when the struct has pointer-bearing json:"-" or
	// unexported fields.
	t.Run("ValueStructIgnoredFieldBoxPoolZeroed", func(t *testing.T) {
		vt := reflect.TypeOf(flatWithIgnoredPtrs{})
		var fv uint64
		plan, err := getOrBuildRootPlan(vt, &fv)
		if err != nil {
			t.Fatal(err)
		}
		if plan.directCap <= 0 || !plan.boxHasPtrs || plan.boxPool == nil {
			t.Fatalf("unexpected plan: directCap=%d boxHasPtrs=%v boxPool=%v", plan.directCap, plan.boxHasPtrs, plan.boxPool != nil)
		}

		// Replace plan.boxPool with a fresh pool whose New records every box allocated
		// for this call, so we deterministically inspect the exact box written by
		// EncodeRoot even if background GC flushes sync.Pool between Put and Get.
		var mu sync.Mutex
		var createdBoxes []*reflect.Value
		origPool := plan.boxPool
		plan.boxPool = &sync.Pool{
			New: func() any {
				v := reflect.New(vt)
				p := &v
				mu.Lock()
				createdBoxes = append(createdBoxes, p)
				mu.Unlock()
				return p
			},
		}
		defer func() { plan.boxPool = origPool }()

		ignored := make([]byte, 8<<20)
		hidden := make([]byte, 8<<20)
		out, ok, err := EncodeRoot(flatWithIgnoredPtrs{OK: true, Ignored: ignored, hidden: hidden}, 0)
		if err != nil || !ok || string(out) != `{"ok":true}` {
			t.Fatalf("unexpected encode result: out=%q ok=%v err=%v", out, ok, err)
		}

		mu.Lock()
		boxes := append([]*reflect.Value(nil), createdBoxes...)
		mu.Unlock()
		if len(boxes) != 1 {
			t.Fatalf("expected exactly 1 box created and used by EncodeRoot, got %d", len(boxes))
		}
		elem := boxes[0].Elem()
		if !elem.FieldByName("Ignored").IsNil() {
			t.Fatalf("written box retained non-nil json:\"-\" slice after EncodeRoot")
		}
		if !elem.FieldByName("hidden").IsNil() {
			t.Fatalf("written box retained non-nil unexported slice after EncodeRoot")
		}
		if elem.FieldByName("OK").Bool() {
			t.Fatalf("written box was not zeroed before returning to boxPool")
		}
		runtime.KeepAlive(ignored)
		runtime.KeepAlive(hidden)
	})

	// 6. Verify direct-flat integer formatting never reallocates when remaining capacity
	// equals exact key + formatted digit width.
	t.Run("ExactCapDirectIntFormatNoGrow", func(t *testing.T) {
		key := []byte(`"k":`)
		uCases := []struct {
			v    uint64
			want string
		}{
			{0, `"k":0`}, {9, `"k":9`}, {10, `"k":10`}, {99, `"k":99`},
			{100, `"k":100`}, {255, `"k":255`}, {999, `"k":999`},
			{1000, `"k":1000`}, {9999, `"k":9999`},
			{10000, `"k":10000`}, {math.MaxUint16, `"k":65535`},
			{math.MaxUint32, `"k":4294967295`}, {math.MaxUint64, `"k":18446744073709551615`},
		}
		for _, tc := range uCases {
			backing := make([]byte, 0, len(tc.want))
			out := appendKeyAndU64Direct(backing, &key[0], len(key), tc.v)
			if string(out) != tc.want {
				t.Fatalf("appendKeyAndU64Direct(%d) = %q, want %q", tc.v, out, tc.want)
			}
			if cap(out) != cap(backing) || &out[0] != &backing[:1][0] {
				t.Fatalf("appendKeyAndU64Direct(%d) reallocated despite exact capacity %d (got cap %d)", tc.v, cap(backing), cap(out))
			}
		}

		iCases := []struct {
			v    int64
			want string
		}{
			{0, `"k":0`}, {-1, `"k":-1`}, {-9, `"k":-9`}, {-10, `"k":-10`}, {-99, `"k":-99`},
			{-100, `"k":-100`}, {math.MinInt8, `"k":-128`}, {-999, `"k":-999`},
			{-1000, `"k":-1000`}, {-9999, `"k":-9999`},
			{-10000, `"k":-10000`}, {math.MinInt16, `"k":-32768`},
			{math.MinInt32, `"k":-2147483648`}, {math.MinInt64, `"k":-9223372036854775808`},
		}
		for _, tc := range iCases {
			backing := make([]byte, 0, len(tc.want))
			out := appendKeyAndI64Direct(backing, &key[0], len(key), tc.v)
			if string(out) != tc.want {
				t.Fatalf("appendKeyAndI64Direct(%d) = %q, want %q", tc.v, out, tc.want)
			}
			if cap(out) != cap(backing) || &out[0] != &backing[:1][0] {
				t.Fatalf("appendKeyAndI64Direct(%d) reallocated despite exact capacity %d (got cap %d)", tc.v, cap(backing), cap(out))
			}
		}
	})
}
