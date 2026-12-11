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

package ast

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func decodeStd(t *testing.T, data string, useNumber bool) interface{} {
	t.Helper()
	var v interface{}
	dec := json.NewDecoder(strings.NewReader(data))
	if useNumber {
		dec.UseNumber()
	}
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("std decode %q: %v", data, err)
	}
	return v
}

func TestInterfaceContractNegativeZero(t *testing.T) {
	const data = `{"a":-0,"b":-0.0,"e":[-0],"n":{"x":-0},"i":0}`
	n := NewRaw(data)
	if !n.IsRaw() {
		t.Fatalf("NewRaw must yield a raw node")
	}
	v, err := n.Interface()
	if err != nil {
		t.Fatalf("Interface(): %v", err)
	}
	want := map[string]interface{}{
		"a": math.Copysign(0, -1),
		"b": math.Copysign(0, -1),
		"i": float64(0),
		"e": []interface{}{math.Copysign(0, -1)},
		"n": map[string]interface{}{"x": math.Copysign(0, -1)},
	}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("Interface() = %#v, want %#v", v, want)
	}

	// parity with encoding/json
	if got := decodeStd(t, data, false); !reflect.DeepEqual(v, got) {
		t.Fatalf("Interface() = %#v, encoding/json = %#v", v, got)
	}

	// every -0 in the tree keeps its sign bit
	for _, f := range []float64{
		v.(map[string]interface{})["a"].(float64),
		v.(map[string]interface{})["b"].(float64),
		v.(map[string]interface{})["e"].([]interface{})[0].(float64),
		v.(map[string]interface{})["n"].(map[string]interface{})["x"].(float64),
	} {
		if !math.Signbit(f) {
			t.Fatalf("negative zero lost its sign: %#v", f)
		}
	}
	// and +0 keeps no sign bit
	if math.Signbit(v.(map[string]interface{})["i"].(float64)) {
		t.Fatalf("positive zero gained a sign bit")
	}
}

func TestInterfaceContractUseNumberNegativeZero(t *testing.T) {
	n := NewRaw(`{"a":-0,"b":-0.0,"big":123456789012345678901234567890}`)
	v, err := n.InterfaceUseNumber()
	if err != nil {
		t.Fatalf("InterfaceUseNumber(): %v", err)
	}
	m := v.(map[string]interface{})
	for _, key := range []string{"a", "b", "big"} {
		nn, ok := m[key].(json.Number)
		if !ok {
			t.Fatalf("%q = %T, want json.Number", key, m[key])
		}
		if key != "big" {
			f, err := nn.Float64()
			if err != nil || !math.Signbit(f) {
				t.Fatalf("json.Number(%q).Float64() = %v, %v; want negative zero", nn, f, err)
			}
		}
	}
	want := decodeStd(t, `{"a":-0,"b":-0.0,"big":123456789012345678901234567890}`, true)
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("InterfaceUseNumber() = %#v, encoding/json = %#v", v, want)
	}
}

func TestInterfaceContractFloat64Parity(t *testing.T) {
	inputs := []string{
		`{}`,
		`[]`,
		`{"i":9007199254740993}`,
		`[1.5,2.25,1e308,-1e-308]`,
		`{"s":"a\"b\nc","n":null,"t":true,"f":false}`,
		`{"deep":{"a":[{"b":1},[2,3],null]}}`,
		`  {"spaced" : [ 1 , 2 ] }  `,
	}
	for _, data := range inputs {
		n := NewRaw(data)
		v, err := n.Interface()
		if err != nil {
			t.Fatalf("Interface(%q): %v", data, err)
		}
		if got := decodeStd(t, data, false); !reflect.DeepEqual(v, got) {
			t.Fatalf("Interface(%q) = %#v, encoding/json = %#v", data, v, got)
		}
	}
}

func TestInterfaceContractTrailingGarbage(t *testing.T) {
	// NewRaw() stores exactly the first parsed json value, so trailing
	// content never reaches Interface(); the two paths agree that only the
	// first value is decoded, same as encoding/json's Decoder.Decode.
	for _, data := range []string{
		`{"a":1} garbage`,
		`[1,2] []`,
		`{"a":1}}`,
		`[1] 0x2`,
	} {
		n := NewRaw(data)
		if !n.IsRaw() {
			t.Fatalf("NewRaw(%q) is not raw", data)
		}
		v, err := n.Interface()
		if err != nil {
			t.Fatalf("Interface(%q): %v", data, err)
		}
		if got := decodeStd(t, data, false); !reflect.DeepEqual(v, got) {
			t.Fatalf("Interface(%q) = %#v, encoding/json first value = %#v", data, v, got)
		}
	}
	// trailing / leading whitespace is fine
	for _, data := range []string{`{"a":1}   `, "\t[1,2]\n", `null`} {
		n := NewRaw(data)
		if _, err := n.Interface(); err != nil {
			t.Fatalf("Interface(%q): %v", data, err)
		}
	}
}

func TestInterfaceContractDuplicateOverflow(t *testing.T) {
	for _, data := range []string{`{"a":1e400,"a":1}`, `[{"a":1e400,"a":1}]`} {
		n := NewRaw(data)
		if _, err := n.Interface(); !errors.Is(err, strconv.ErrRange) {
			t.Fatalf("Interface(%s): got %v, want range error", data, err)
		}
		n = NewRaw(data)
		if _, err := n.InterfaceUseNumber(); err != nil {
			t.Fatalf("InterfaceUseNumber(%s): %v", data, err)
		}
	}
}

func TestInterfaceContractRawState(t *testing.T) {
	for _, convert := range []func(*Node) (interface{}, error){(*Node).Interface, (*Node).InterfaceUseNumber} {
		n := NewRaw(`{ "a": 1 }`)
		if _, err := convert(&n); err != nil {
			t.Fatal(err)
		}
		raw, err := n.Raw()
		if err != nil || n.IsRaw() || raw != `{"a":1}` {
			t.Fatalf("Raw() = %q, %v; IsRaw() = %v", raw, err, n.IsRaw())
		}
	}
}

func BenchmarkInterfaceRawScalarObject(b *testing.B) {
	const data = `{"name":"sonic","count":42,"enabled":true,"empty":null,"ratio":1.5,"other":false}`
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		n := NewRaw(data)
		if _, err := n.Interface(); err != nil {
			b.Fatal(err)
		}
	}
}
