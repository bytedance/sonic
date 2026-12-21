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
	stdjson "encoding/json"
	"errors"
	"reflect"
	"runtime"
	"testing"
	"unsafe"

	"github.com/bytedance/sonic/internal/decoder/consts"
	derr "github.com/bytedance/sonic/internal/riscv/decoder/errors"
)

type idxMapStrPayload struct {
	ID     int64             `json:"id"`
	Name   string            `json:"name"`
	Code   int32             `json:"code"`
	Active bool              `json:"active"`
	Region string            `json:"region"`
	Extra  map[string]string `json:"extra"`
}

type idxMapStrNamedType map[string]string

type idxMapStrNamedPayload struct {
	ID    int64              `json:"id"`
	Extra idxMapStrNamedType `json:"extra"`
}

type idxMapStrIntPayload struct {
	ID    int64          `json:"id"`
	Extra map[string]int `json:"extra"`
}

type idxMapStrNestedPayload struct {
	ReqID string             `json:"req_id"`
	Inner idxMapStrPayload   `json:"inner"`
	Items []idxMapStrPayload `json:"items"`
}

const (
	mapStrJSON19B  = `{"id":1,"extra":{}}`
	mapStrJSON73B  = `{"id":1024,"name":"order-svc","code":200,"active":true,"region":"us-east-1"}`
	mapStrJSON93B  = `{"id":1024,"name":"order-svc","code":200,"active":true,"extra":{"env":"prod","az":"us-east"}}`
	mapStrJSON204B = `{"id":987654321,"name":"checkout-gateway","code":200,"active":true,"region":"ap-southeast-1","extra":{"trace_id":"4bf92f3577b34da6","tenant":"retail","tier":"gold","version":"v2.14.3","caller":"edge-api"}}`
	mapStrJSON418B = `{"id":987654321,"name":"checkout-gateway-prod-cluster-01","code":200,"active":true,"region":"ap-southeast-1","extra":{"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","span_id":"00f067aa0ba902b7","tenant":"retail-global-enterprise","tier":"platinum","version":"v2.14.3-rc1","caller":"edge-api-gateway","route":"/v2/checkout/orders/confirm","client_ip":"10.240.18.92","idc":"sin-az2","cluster":"order-main-01"}}`
)

func TestValidatedMapStrStrRouting(t *testing.T) {
	t.Run("ShortPayloadsHitIndex", func(t *testing.T) {
		cases := []struct {
			name string
			src  string
		}{
			{"19B_empty_extra", mapStrJSON19B},
			{"73B_omitted_extra", mapStrJSON73B},
			{"93B_2_entries", mapStrJSON93B},
			{"204B_5_entries", mapStrJSON204B},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var w routeWitness
				var dst idxMapStrPayload
				_, end, err := decodeOneWithControl(tc.src, 0, &dst, &decodeTestControl{witness: &w})
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if end != len(tc.src) {
					t.Fatalf("end=%d want %d", end, len(tc.src))
				}
				if w.IndexRouteSelected != 1 || w.IndexBinderEntered != 1 || w.TapeRouteSelected != 0 || w.SchemaRouteSelected != 0 {
					t.Fatalf("expected index route for len=%d, got witness=%+v", len(tc.src), w)
				}
			})
		}
	})

	t.Run("MediumPayloadStaysOnSchemaRoute", func(t *testing.T) {
		var w routeWitness
		var dst idxMapStrPayload
		_, end, err := decodeOneWithControl(mapStrJSON418B, 0, &dst, &decodeTestControl{witness: &w})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if end != len(mapStrJSON418B) {
			t.Fatalf("end=%d want %d", end, len(mapStrJSON418B))
		}
		if w.SchemaRouteSelected != 1 || w.IndexRouteSelected != 0 || w.TapeRouteSelected != 0 {
			t.Fatalf("expected schema route for len=%d, got witness=%+v", len(mapStrJSON418B), w)
		}
	})

	t.Run("NamedAndNonStringMapStayOnTape", func(t *testing.T) {
		src := `{"id":1,"extra":{"a":"1"}}`
		var w1 routeWitness
		var dstNamed idxMapStrNamedPayload
		if _, _, err := decodeOneWithControl(src, 0, &dstNamed, &decodeTestControl{witness: &w1}); err != nil {
			t.Fatalf("named map err: %v", err)
		}
		if w1.IndexRouteSelected != 0 || w1.TapeRouteSelected != 1 {
			t.Fatalf("named map should stay on tape in v1, got witness=%+v", w1)
		}

		srcInt := `{"id":1,"extra":{"a":1}}`
		var w2 routeWitness
		var dstInt idxMapStrIntPayload
		if _, _, err := decodeOneWithControl(srcInt, 0, &dstInt, &decodeTestControl{witness: &w2}); err != nil {
			t.Fatalf("map[string]int err: %v", err)
		}
		if w2.IndexRouteSelected != 0 || w2.TapeRouteSelected != 1 {
			t.Fatalf("map[string]int should stay on tape in v1, got witness=%+v", w2)
		}
	})

	t.Run("NestedAndSliceStructsHitIndex", func(t *testing.T) {
		src := `{"req_id":"r1","inner":{"id":1,"extra":{"k":"v"}},"items":[{"id":2,"extra":{"a":"b"}}]}`
		var w routeWitness
		var dst idxMapStrNestedPayload
		if _, _, err := decodeOneWithControl(src, 0, &dst, &decodeTestControl{witness: &w}); err != nil {
			t.Fatalf("nested err: %v", err)
		}
		if w.IndexRouteSelected != 1 || w.IndexBinderEntered != 1 || w.TapeRouteSelected != 0 {
			t.Fatalf("expected index route for nested struct/slice, got witness=%+v", w)
		}
		if dst.ReqID != "r1" || dst.Inner.Extra["k"] != "v" || len(dst.Items) != 1 || dst.Items[0].Extra["a"] != "b" {
			t.Fatalf("unexpected decoded nested payload: %+v", dst)
		}
	})
}

func cloneMapStrPayload(in idxMapStrPayload) idxMapStrPayload {
	out := in
	if in.Extra != nil {
		out.Extra = make(map[string]string, len(in.Extra))
		for k, v := range in.Extra {
			out.Extra[k] = v
		}
	}
	return out
}

func assertSameDecodeErr(t *testing.T, label string, errIdx, errTape error) {
	t.Helper()
	if (errIdx == nil) != (errTape == nil) {
		t.Fatalf("%s: error presence mismatch: idx=%v tape=%v", label, errIdx, errTape)
	}
	if errIdx == nil {
		return
	}
	var mIdx, mTape derr.MismatchTypeError
	okIdx := errors.As(errIdx, &mIdx)
	okTape := errors.As(errTape, &mTape)
	if okIdx != okTape {
		t.Fatalf("%s: MismatchTypeError presence mismatch: idx=%T(%v) tape=%T(%v)", label, errIdx, errIdx, errTape, errTape)
	}
	if okIdx {
		if mIdx.Pos != mTape.Pos || mIdx.Type != mTape.Type || mIdx.Src != mTape.Src {
			t.Fatalf("%s: MismatchTypeError mismatch:\n  idx:  pos=%d type=%v src=%q\n  tape: pos=%d type=%v src=%q",
				label, mIdx.Pos, mIdx.Type, mIdx.Src, mTape.Pos, mTape.Type, mTape.Src)
		}
	}
}

func TestValidatedMapStrStrSemantics(t *testing.T) {
	baseReused := idxMapStrPayload{
		ID:     7,
		Name:   "init",
		Code:   10,
		Active: true,
		Region: "old-reg",
		Extra:  map[string]string{"keep": "old", "a": "stale", "b": "stale"},
	}

	validCases := []struct {
		name string
		src  string
		init idxMapStrPayload
	}{
		{"fresh_omitted", mapStrJSON73B, idxMapStrPayload{}},
		{"fresh_null", `{"id":2,"extra":null}`, idxMapStrPayload{}},
		{"fresh_empty", mapStrJSON19B, idxMapStrPayload{}},
		{"fresh_basic", mapStrJSON93B, idxMapStrPayload{}},
		{"fresh_5_entries", mapStrJSON204B, idxMapStrPayload{}},
		{"fresh_dup_keys", `{"id":3,"extra":{"a":"1","b":"2","a":"3","":"empty","":"last"}}`, idxMapStrPayload{}},
		{"fresh_escaped", `{"id":4,"extra":{"k\"1\n":"v\\1\t","u\u4e2d":"val\u0041\uD83D\uDE00","":"x"}}`, idxMapStrPayload{}},
		{"fresh_entry_null", `{"id":5,"extra":{"a":"1","b":null,"c":"3"}}`, idxMapStrPayload{}},
		{"reused_omitted", mapStrJSON73B, baseReused},
		{"reused_null", `{"id":2,"extra":null}`, baseReused},
		{"reused_empty", mapStrJSON19B, baseReused},
		{"reused_merge", `{"id":6,"extra":{"a":"new","d":"added"}}`, baseReused},
		{"reused_entry_null", `{"id":6,"extra":{"b":null,"d":"added"}}`, baseReused},
		{"reused_dup_keys", `{"id":6,"extra":{"a":"first","a":"second","keep":"updated"}}`, baseReused},
		{"reused_escaped", `{"id":6,"extra":{"k\n":"v\t","keep":"v\"2"}}`, baseReused},
	}

	for _, copyOpt := range []uint64{0, 1 << consts.F_copy_string} {
		optName := "nocopy"
		if copyOpt != 0 {
			optName = "copy"
		}
		for _, tc := range validCases {
			t.Run(optName+"/"+tc.name, func(t *testing.T) {
				dstIdx := cloneMapStrPayload(tc.init)
				dstTape := cloneMapStrPayload(tc.init)
				dstStd := cloneMapStrPayload(tc.init)

				var w routeWitness
				_, endIdx, errIdx := decodeOneWithControl(tc.src, copyOpt, &dstIdx, &decodeTestControl{forceRep: repForceIndex, witness: &w})
				_, endTape, errTape := decodeOneWithControl(tc.src, copyOpt, &dstTape, &decodeTestControl{forceRep: repForceTape})
				errStd := stdjson.Unmarshal([]byte(tc.src), &dstStd)

				if errIdx != nil || errTape != nil || errStd != nil {
					t.Fatalf("unexpected err: idx=%v tape=%v std=%v", errIdx, errTape, errStd)
				}
				if w.IndexBinderEntered != 1 || w.TapeRouteSelected != 0 {
					t.Fatalf("expected forced index bind, got witness=%+v", w)
				}
				if endIdx != endTape {
					t.Fatalf("end mismatch: idx=%d tape=%d", endIdx, endTape)
				}
				if !reflect.DeepEqual(dstIdx, dstTape) {
					t.Fatalf("idx != tape:\n  idx:  %#v\n  tape: %#v", dstIdx, dstTape)
				}
				if !reflect.DeepEqual(dstIdx, dstStd) {
					t.Fatalf("idx != stdjson:\n  idx: %#v\n  std: %#v", dstIdx, dstStd)
				}
			})
		}
	}

	t.Run("CopyStringMutationSafety", func(t *testing.T) {
		buf := []byte(`{"id":11,"name":"svc","extra":{"plain_k":"plain_v","esc\nk":"esc\nv"}}`)
		s := unsafe.String(unsafe.SliceData(buf), len(buf))
		var w routeWitness
		var dst idxMapStrPayload
		_, _, err := decodeOneWithControl(s, 1<<consts.F_copy_string, &dst, &decodeTestControl{forceRep: repForceIndex, witness: &w})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if w.IndexBinderEntered != 1 {
			t.Fatalf("expected index binder, got %+v", w)
		}
		for i := range buf {
			buf[i] = 'X'
		}
		want := map[string]string{"plain_k": "plain_v", "esc\nk": "esc\nv"}
		if dst.Name != "svc" || !reflect.DeepEqual(dst.Extra, want) {
			t.Fatalf("CopyString leaked input slice mutation: got name=%q extra=%#v", dst.Name, dst.Extra)
		}
	})

	t.Run("CopyStringEmptyKeyAndValueDetachedFromInput", func(t *testing.T) {
		payloads := []struct {
			name string
			raw  string
			want map[string]string
		}{
			{"empty_key_and_empty_val", `{"name":"","extra":{"":""}}`, map[string]string{"": ""}},
			{"empty_key_and_val_mixed", `{"name":"","extra":{"k":"","":"v"}}`, map[string]string{"k": "", "": "v"}},
		}
		for _, tc := range payloads {
			t.Run(tc.name, func(t *testing.T) {
				buf := make([]byte, 1<<20)
				copy(buf, tc.raw)
				lo := uintptr(unsafe.Pointer(&buf[0]))
				hi := lo + uintptr(len(buf))
				pointsInto := func(s string) bool {
					p := uintptr(unsafe.Pointer(unsafe.StringData(s)))
					return p >= lo && p <= hi
				}

				var dst idxMapStrPayload
				var w routeWitness
				s := unsafe.String(&buf[0], len(tc.raw))
				_, _, err := decodeOneWithControl(s, 1<<consts.F_copy_string, &dst, &decodeTestControl{witness: &w})
				if err != nil {
					t.Fatalf("unexpected err: %v", err)
				}
				if w.IndexBinderEntered != 1 || w.TapeRouteSelected != 0 {
					t.Fatalf("expected index binder, got witness=%+v", w)
				}
				if !reflect.DeepEqual(dst.Extra, tc.want) {
					t.Fatalf("got extra=%#v want %#v", dst.Extra, tc.want)
				}

				if pointsInto(dst.Name) {
					t.Fatalf("struct string field %q still points into input buffer", dst.Name)
				}
				for k, v := range dst.Extra {
					if pointsInto(k) {
						t.Fatalf("map key %q still points into input buffer", k)
					}
					if pointsInto(v) {
						t.Fatalf("map value %q for key %q still points into input buffer", v, k)
					}
				}
				runtime.KeepAlive(buf)
			})
		}
	})

	errCases := []struct {
		name string
		src  string
		init idxMapStrPayload
	}{
		{"field_mismatch_array_fresh", `{"id":1,"extra":[1,2],"name":"ok"}`, idxMapStrPayload{}},
		{"field_mismatch_array_reused", `{"id":1,"extra":[1,2],"name":"ok"}`, baseReused},
		{"field_mismatch_string", `{"id":1,"extra":"nope","name":"ok"}`, baseReused},
		{"field_mismatch_number", `{"id":1,"extra":42,"name":"ok"}`, idxMapStrPayload{}},
		{"field_mismatch_bool", `{"id":1,"extra":true,"name":"ok"}`, idxMapStrPayload{}},
		{"entry_mismatch_scalar_fresh", `{"id":1,"extra":{"ok1":"v1","bad":123,"ok2":"v2"},"name":"done"}`, idxMapStrPayload{}},
		{"entry_mismatch_scalar_reused", `{"id":1,"extra":{"a":123,"ok2":"v2"},"name":"done"}`, baseReused},
		{"entry_mismatch_nested_containers", `{"id":1,"extra":{"a":"1","obj":{"nested":[1,2]},"arr":[true,false],"b":"2"},"name":"after"}`, idxMapStrPayload{}},
		{"entry_mismatch_then_dup_valid", `{"id":1,"extra":{"k":123,"k":"recovered"},"name":"after"}`, idxMapStrPayload{}},
		{"earlier_field_err_wins", `{"id":"bad","extra":{"a":123,"b":"2"},"name":"ok"}`, idxMapStrPayload{}},
		{"extra_err_before_later_field_err", `{"extra":{"a":123,"b":"2"},"id":"bad","name":"ok"}`, idxMapStrPayload{}},
	}

	for _, tc := range errCases {
		t.Run("err/"+tc.name, func(t *testing.T) {
			dstIdx := cloneMapStrPayload(tc.init)
			dstTape := cloneMapStrPayload(tc.init)

			var w routeWitness
			_, endIdx, errIdx := decodeOneWithControl(tc.src, 0, &dstIdx, &decodeTestControl{forceRep: repForceIndex, witness: &w})
			_, endTape, errTape := decodeOneWithControl(tc.src, 0, &dstTape, &decodeTestControl{forceRep: repForceTape})

			if w.IndexBinderEntered != 1 || w.TapeRouteSelected != 0 {
				t.Fatalf("expected index binder, got witness=%+v", w)
			}
			if endIdx != endTape {
				t.Fatalf("end mismatch: idx=%d tape=%d", endIdx, endTape)
			}
			assertSameDecodeErr(t, tc.name, errIdx, errTape)
			if !reflect.DeepEqual(dstIdx, dstTape) {
				t.Fatalf("post-error target state mismatch:\n  idx:  %#v\n  tape: %#v", dstIdx, dstTape)
			}
		})
	}
}

func BenchmarkValidatedMapStrStr(b *testing.B) {
	cases := []struct {
		name string
		src  string
		opts uint64
	}{
		{"Short19B_EmptyExtra", mapStrJSON19B, 0},
		{"Short73B_OmittedExtra", mapStrJSON73B, 0},
		{"Short93B_2Entries", mapStrJSON93B, 0},
		{"Short204B_5Entries", mapStrJSON204B, 0},
		{"Short204B_5Entries_CopyStr", mapStrJSON204B, 1 << consts.F_copy_string},
		{"Med418B_SchemaRoute", mapStrJSON418B, 0},
	}

	for _, tc := range cases {
		b.Run(tc.name+"/Fresh/Auto", func(b *testing.B) {
			b.SetBytes(int64(len(tc.src)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var dst idxMapStrPayload
				if _, _, err := DecodeOne(tc.src, tc.opts, &dst); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(tc.name+"/Fresh/Tape", func(b *testing.B) {
			ctrl := &decodeTestControl{forceRep: repForceTape}
			b.SetBytes(int64(len(tc.src)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var dst idxMapStrPayload
				if _, _, err := decodeOneWithControl(tc.src, tc.opts, &dst, ctrl); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(tc.name+"/Reused/Auto", func(b *testing.B) {
			var dst idxMapStrPayload
			dst.Extra = make(map[string]string, 8)
			if _, _, err := DecodeOne(tc.src, tc.opts, &dst); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(tc.src)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, _, err := DecodeOne(tc.src, tc.opts, &dst); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(tc.name+"/Reused/Tape", func(b *testing.B) {
			ctrl := &decodeTestControl{forceRep: repForceTape}
			var dst idxMapStrPayload
			dst.Extra = make(map[string]string, 8)
			if _, _, err := decodeOneWithControl(tc.src, tc.opts, &dst, ctrl); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(tc.src)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, _, err := decodeOneWithControl(tc.src, tc.opts, &dst, ctrl); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
