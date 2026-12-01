//go:build (amd64 && go1.20 && !go1.27) || (arm64 && go1.20 && !go1.27)
// +build amd64,go1.20,!go1.27 arm64,go1.20,!go1.27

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

// These tests pin DecodeGeneric's fail-closed contract: trailing non-space
// content after the first json value must report ok=false (letting the ast
// package fall back), trailing whitespace is accepted, and the negative-zero
// sign is preserved in both number modes.

import (
	"encoding/json"
	"math"
	"testing"
)

func TestDecodeGenericTrailingContent(t *testing.T) {
	bad := []string{
		`{"a":1} garbage`,
		`[1,2] []`,
		`{"a":1}}`,
		`null 0`,
	}
	for _, s := range bad {
		if _, ok := DecodeGeneric(s, false); ok {
			t.Fatalf("DecodeGeneric(%q) accepted trailing content", s)
		}
		if _, ok := DecodeGeneric(s, true); ok {
			t.Fatalf("DecodeGeneric(%q, useNumber) accepted trailing content", s)
		}
	}
	good := []string{`{"a":1}   `, "\t[1,2]\n", " null ", `{"a":-0}`}
	for _, s := range good {
		if _, ok := DecodeGeneric(s, false); !ok {
			t.Fatalf("DecodeGeneric(%q) rejected valid input", s)
		}
	}
}

func TestDecodeGenericNumberContract(t *testing.T) {
	const src = `{"a":-0,"b":-0.0,"i":0,"e":[-0]}`

	v, ok := DecodeGeneric(src, false)
	if !ok {
		t.Fatalf("DecodeGeneric(useNumber=false) failed")
	}
	m := v.(map[string]interface{})
	for _, k := range []string{"a", "b"} {
		f, isF := m[k].(float64)
		if !isF {
			t.Fatalf("%q = %T, want float64 (useNumber=false contract)", k, m[k])
		}
		if !math.Signbit(f) {
			t.Fatalf("%q lost its negative-zero sign: %#v", k, f)
		}
	}
	if ef := m["e"].([]interface{})[0].(float64); !math.Signbit(ef) {
		t.Fatalf("array element lost its negative-zero sign: %#v", ef)
	}
	if math.Signbit(m["i"].(float64)) {
		t.Fatalf("positive zero gained a sign bit")
	}
	// no json.Number may leak in the float64 contract
	if err := checkNoJSONNumber(v); err != nil {
		t.Fatalf("float64 contract violated: %v", err)
	}

	v, ok = DecodeGeneric(src, true)
	if !ok {
		t.Fatalf("DecodeGeneric(useNumber=true) failed")
	}
	m = v.(map[string]interface{})
	for _, k := range []string{"a", "b", "i"} {
		if _, isN := m[k].(json.Number); !isN {
			t.Fatalf("%q = %T, want json.Number (useNumber=true contract)", k, m[k])
		}
	}
	if s := m["a"].(json.Number); s != "-0" {
		t.Fatalf("a = %q, want %q", s, "-0")
	}
}

func checkNoJSONNumber(v interface{}) error {
	switch x := v.(type) {
	case map[string]interface{}:
		for _, e := range x {
			if err := checkNoJSONNumber(e); err != nil {
				return err
			}
		}
	case []interface{}:
		for _, e := range x {
			if err := checkNoJSONNumber(e); err != nil {
				return err
			}
		}
	case json.Number:
		return &json.UnsupportedValueError{}
	}
	return nil
}
