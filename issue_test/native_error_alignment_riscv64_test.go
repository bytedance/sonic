//go:build riscv64 && go1.21 && !sonic_compat && ((go1.26 && riscv64.rva22u64) || sonic_scalar)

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
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/decoder"
)

func TestNativeAnyFloatOverflow(t *testing.T) {
	check := func(t *testing.T, err error, src, token string) {
		t.Helper()
		pos := strings.Index(src, token) + len(token)
		e, ok := err.(decoder.SyntaxError)
		if !ok || e.Pos != pos || e.Code != 8 || e.Msg != "" || e.Src != src {
			t.Fatalf("%q: got %#v, want float infinity at %d", src, err, pos)
		}
	}
	const obj = `{"F":[1,-1e9999,2]}`
	for _, tc := range []struct {
		name string
		api  sonic.API
	}{
		{"default", sonic.ConfigDefault},
		{"copy", sonic.Config{CopyString: true}.Froze()},
		{"int64", sonic.Config{UseInt64: true}.Froze()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v any
			check(t, tc.api.UnmarshalFromString(" 1e9999 ", &v), " 1e9999 ", "1e9999")
			check(t, tc.api.NewDecoder(strings.NewReader(obj)).Decode(&v), obj, "-1e9999")
			var typed struct{ F any }
			b := []byte(obj)
			err := tc.api.Unmarshal(b, &typed)
			for i := range b {
				b[i] = 'x'
			}
			check(t, err, obj, "-1e9999")
			var float float64
			v = &float
			if _, ok := tc.api.UnmarshalFromString("1e9999", &v).(*decoder.MismatchTypeError); !ok {
				t.Fatal("a concrete float destination must report a type mismatch")
			}
		})
	}
	d := decoder.NewDecoder("0 " + obj)
	var i int
	if err := d.Decode(&i); err != nil {
		t.Fatal(err)
	}
	var v any
	check(t, d.Decode(&v), "0 "+obj, "-1e9999")
	api := sonic.Config{UseNumber: true}.Froze()
	if err := api.UnmarshalFromString("-1e9999", &v); err != nil || v != json.Number("-1e9999") {
		t.Fatalf("UseNumber: got (%#v, %v)", v, err)
	}
}

type callbackMismatchProbe struct{ err error }

func (p *callbackMismatchProbe) UnmarshalJSON([]byte) error { return p.err }

func TestNativeScalarMismatchTypes(t *testing.T) {
	type (
		nInt     int
		nI8      int8
		nI16     int16
		nI32     int32
		nI64     int64
		nUint    uint
		nU8      uint8
		nU16     uint16
		nU32     uint32
		nU64     uint64
		nUPtr    uintptr
		nFloat32 float32
		nFloat64 float64
		nBool    bool
		nString  string
	)
	for _, tc := range []struct{ value, want any }{
		{uint(0), uint64(0)}, {uintptr(0), uint64(0)},
		{nInt(0), int64(0)}, {nI8(0), int8(0)}, {nI16(0), int16(0)},
		{nI32(0), int32(0)}, {nI64(0), int64(0)},
		{nUint(0), uint64(0)}, {nU8(0), uint8(0)}, {nU16(0), uint16(0)},
		{nU32(0), uint32(0)}, {nU64(0), uint64(0)}, {nUPtr(0), uint64(0)},
		{nFloat32(0), float32(0)}, {nFloat64(0), float64(0)}, {nBool(false), false},
		{nString(""), nString("")},
	} {
		dst := reflect.New(reflect.TypeOf(tc.value)).Interface()
		err := sonic.UnmarshalString(`{"k":1}`, dst)
		e, ok := err.(*decoder.MismatchTypeError)
		if !ok || e.Type != reflect.TypeOf(tc.want) || e.Pos != 0 {
			t.Errorf("target %T: got %T %#v, want mismatch for %T at byte 0", tc.value, err, err, tc.want)
		}
	}
}

func TestNativeMismatchLocationsAndCallbackIdentity(t *testing.T) {
	const record = `{"N":"bad"}`
	for _, api := range []struct {
		name       string
		wantSource string
		start      int
		decode     func(any) error
	}{
		{"string", record, 0, func(v any) error { return sonic.ConfigDefault.UnmarshalFromString(record, v) }},
		{"bytes", record, 0, func(v any) error {
			b := []byte(record)
			err := sonic.Unmarshal(b, v)
			for i := range b {
				b[i] = 'x'
			}
			return err
		}},
		{"multi", "0 " + record, 2, func(v any) error {
			d := decoder.NewDecoder("0 " + record)
			var first int
			if err := d.Decode(&first); err != nil {
				return err
			}
			return d.Decode(v)
		}},
		{"stream", record, 0, func(v any) error { return sonic.ConfigStd.NewDecoder(strings.NewReader(record)).Decode(v) }},
	} {
		t.Run(api.name, func(t *testing.T) {
			var v struct{ N int }
			err := api.decode(&v)
			m, ok := err.(*decoder.MismatchTypeError)
			if !ok || m.Pos != api.start+5 || m.Src != api.wantSource || m.Type != reflect.TypeOf(int64(0)) {
				t.Fatalf("got %T %#v", err, err)
			}
			custom := decoder.MismatchTypeError{Src: "callback", Pos: 4, Type: reflect.TypeOf(false)}
			for _, sentinel := range []error{custom, &custom} {
				dst := callbackMismatchProbe{sentinel}
				if got := api.decode(&dst); got != sentinel {
					t.Fatalf("callback: got %T %#v, want %T %#v", got, got, sentinel, sentinel)
				}
			}
		})
	}
}

type callbackSyntaxProbe struct{ err error }

func (v *callbackSyntaxProbe) UnmarshalJSON([]byte) error { return v.err }

func TestNativeStructuralSyntaxError(t *testing.T) {
	for _, api := range []struct {
		name   string
		prefix string
		decode func(string, any) error
	}{
		{"string", "", func(s string, v any) error { return sonic.ConfigStd.UnmarshalFromString(s, v) }},
		{"bytes", "", func(s string, v any) error {
			b := []byte(s)
			err := sonic.ConfigStd.Unmarshal(b, v)
			for i := range b {
				b[i] = 'x'
			}
			return err
		}},
		{"multi", "0 ", func(s string, v any) error {
			d := decoder.NewDecoder("0 " + s)
			d.ValidateString()
			var a int
			if err := d.Decode(&a); err != nil {
				return err
			}
			return d.Decode(v)
		}},
		{"stream", "", func(s string, v any) error { return sonic.ConfigStd.NewDecoder(strings.NewReader(s)).Decode(v) }},
	} {
		t.Run(api.name, func(t *testing.T) {
			for _, tc := range []struct {
				json string
				pos  int
			}{
				{`{"N":3,}`, 7},
				{`[1,]`, 3},
				{`{"N" 3}`, 5},
				{`[1 2]`, 3},
			} {
				var out any
				err := api.decode(tc.json, &out)
				e, ok := err.(decoder.SyntaxError)
				if !ok || e.Pos != tc.pos+len(api.prefix) || e.Code != 2 || e.Src != api.prefix+tc.json {
					t.Fatalf("%q: got %T %#v", tc.json, err, err)
				}
				want := decoder.SyntaxError{Pos: e.Pos, Src: e.Src, Code: 2}
				if e.Msg != "" || e.Message() != "invalid char" || e.Error() != want.Error() {
					t.Fatalf("%q: got %T %#v", tc.json, err, err)
				}
			}
			custom := decoder.SyntaxError{Src: "callback", Pos: 4, Code: 1, Msg: "user error"}
			for _, sentinel := range []error{custom, &custom} {
				v := callbackSyntaxProbe{sentinel}
				if got := api.decode(`{"N":3}`, &v); got != sentinel {
					t.Fatalf("callback: got %T %#v, want %T %#v", got, got, sentinel, sentinel)
				}
			}
		})
	}
}

func TestNativeNumberSyntaxError(t *testing.T) {
	check := func(src string, err error, pos, code int) {
		t.Helper()
		e, ok := err.(decoder.SyntaxError)
		if !ok || e.Pos != pos || int(e.Code) != code || e.Src != src {
			t.Fatalf("%q: got %T %#v, want pos=%d code=%d", src, err, err, pos, code)
		}
	}

	var value any
	check("1e", sonic.UnmarshalString("1e", &value), 2, 1)
	useNumber := sonic.Config{UseNumber: true}.Froze()
	check("1e", useNumber.UnmarshalFromString("1e", &value), 1, 2)

	var ints []int
	check("[-]", sonic.Unmarshal([]byte("[-]"), &ints), 2, 2)
	var obj struct{ F float64 }
	const src = `{"F":--1}`
	check(src, sonic.ConfigDefault.NewDecoder(strings.NewReader(src)).Decode(&obj), 6, 2)
}
