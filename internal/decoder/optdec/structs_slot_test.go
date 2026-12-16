/*
 * Copyright 2021 ByteDance Inc.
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
	"reflect"
	"testing"
	"unsafe"

	"github.com/bytedance/sonic/internal/resolver"
)

// slotTestStruct covers direct fields of assorted kinds (the slots fast path).
type slotTestStruct struct {
	UserID   int64       `json:"user_id"`
	Nickname string      `json:"nickname"`
	Extra    interface{} `json:"extra"`
	Raw      []byte      `json:"raw"`
	Tags     []string    `json:"tags"`
	Inner    struct {
		Deep int `json:"deep"`
	} `json:"inner"`
}

// compileSlots compiles vt through the real compiler and returns its
// structDecoder, failing the test on any compile error.
func compileSlots(t *testing.T, vt interface{}) *structDecoder {
	t.Helper()
	d, err := newCompiler().compileType(reflect.TypeOf(vt))
	if err != nil {
		t.Fatalf("compile %T: %v", vt, err)
	}
	sd, ok := d.(*structDecoder)
	if !ok {
		t.Fatalf("compile %T: got %T, want *structDecoder", vt, d)
	}
	return sd
}

// slotUnmarshal decodes data into out via the package's own Decode entry.
func slotUnmarshal(t *testing.T, data string, out interface{}) error {
	t.Helper()
	s := data
	i := 0
	return Decode(&s, &i, 0, out)
}

// TestSlotLayoutPinned pins the fieldSlot layout: it must stay strictly
// smaller than fieldEntry (the wide resolver metadata) so the hot path
// scans a compact array; exact size is platform-specific.
func TestSlotLayoutPinned(t *testing.T) {
	if sz := unsafe.Sizeof(fieldSlot{}); sz >= unsafe.Sizeof(fieldEntry{}) {
		t.Fatalf("fieldSlot size = %d, want < %d (fieldEntry)", sz, unsafe.Sizeof(fieldEntry{}))
	}
}

// TestSlotDecodersMatchEntries ensures slots[i] carries the same first-hop
// offset as the resolver metadata; the decFunc identity is verified
// behaviorally by the e2e tests below.
func TestSlotDecodersMatchEntries(t *testing.T) {
	vt := slotTestStruct{}
	fv := resolver.ResolveStruct(reflect.TypeOf(vt))
	d := compileSlots(t, vt)
	if len(d.slots) != len(fv) {
		t.Fatalf("slots len = %d, want %d", len(d.slots), len(fv))
	}
	for i := range fv {
		if d.slots[i].offset != fv[i].Path[0].Size {
			t.Fatalf("slot %d: offset = %d, want %d", i, d.slots[i].offset, fv[i].Path[0].Size)
		}
		if d.slots[i].dec == nil {
			t.Fatalf("slot %d: nil dec", i)
		}
	}
}

// TestSlotDecodesPointerFields is an end-to-end semantic guard for the slots path.
func TestSlotDecodesPointerFields(t *testing.T) {
	data := `{"user_id":123,"nickname":"bob","extra":{"a":1},"raw":"aGk=","tags":["x","y"],"inner":{"deep":9}}`
	var v slotTestStruct
	if err := slotUnmarshal(t, data, &v); err != nil {
		t.Fatal(err)
	}
	if v.UserID != 123 || v.Nickname != "bob" || string(v.Raw) != "hi" ||
		len(v.Tags) != 2 || v.Tags[1] != "y" || v.Inner.Deep != 9 {
		t.Fatalf("decoded = %+v", v)
	}
}

// TestSlotDecodesMissingFields: absent keys leave zero values.
func TestSlotDecodesMissingFields(t *testing.T) {
	var v slotTestStruct
	if err := slotUnmarshal(t, `{"user_id":7}`, &v); err != nil {
		t.Fatal(err)
	}
	if v.UserID != 7 || v.Nickname != "" || v.Inner.Deep != 0 || v.Tags != nil {
		t.Fatalf("decoded = %+v", v)
	}
}

// TestSlotDecodesUnknownFields: unknown keys skip cleanly (no OOB on slots).
func TestSlotDecodesUnknownFields(t *testing.T) {
	var v slotTestStruct
	if err := slotUnmarshal(t, `{"user_id":1,"unknown_a":2,"unknown_b":null,"nickname":"n"}`, &v); err != nil {
		t.Fatal(err)
	}
	if v.UserID != 1 || v.Nickname != "n" {
		t.Fatalf("decoded = %+v", v)
	}
}

// TestSlotDecodesCaseInsensitive exercises fold hits mapping to correct slots.
func TestSlotDecodesCaseInsensitive(t *testing.T) {
	var v slotTestStruct
	if err := slotUnmarshal(t, `{"USER_ID":11,"NickName":"abc","INNER":{"DEEP":5}}`, &v); err != nil {
		t.Fatal(err)
	}
	if v.UserID != 11 || v.Nickname != "abc" || v.Inner.Deep != 5 {
		t.Fatalf("decoded = %+v", v)
	}
}

// TestSlotDecodesDuplicateKeys: last-wins through the slot path.
func TestSlotDecodesDuplicateKeys(t *testing.T) {
	var v slotTestStruct
	if err := slotUnmarshal(t, `{"user_id":1,"user_id":2,"nickname":"a","nickname":"b"}`, &v); err != nil {
		t.Fatal(err)
	}
	if v.UserID != 2 || v.Nickname != "b" {
		t.Fatalf("decoded = %+v", v)
	}
}

// --- wide-struct decode benchmarks (hot-path coverage for slots) ---

var slotBenchSink interface{}

// BenchmarkSlotsTwitterWideStruct: many wide structs (User: ~30 fields each),
// stressing the per-field slots lookup/dec/offset hot path.
func BenchmarkSlotsTwitterWideStruct(b *testing.B) {
	var out TwitterStruct
	if err := benchSlotDecode(TwitterJson, &out); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(TwitterJson)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var v TwitterStruct
		if err := benchSlotDecode(TwitterJson, &v); err != nil {
			b.Fatal(err)
		}
		slotBenchSink = v.Statuses
	}
}

// BenchmarkSlotsSmallStruct: tiny structs where the loop itself dominates.
func BenchmarkSlotsSmallStruct(b *testing.B) {
	var out slotTestStruct
	if err := benchSlotDecode(`{"user_id":1,"nickname":"n"}`, &out); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var v slotTestStruct
		if err := benchSlotDecode(`{"user_id":1,"nickname":"n"}`, &v); err != nil {
			b.Fatal(err)
		}
	}
}

func benchSlotDecode(data string, out interface{}) error {
	s := data
	i := 0
	return Decode(&s, &i, 0, out)
}
