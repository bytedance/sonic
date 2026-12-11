//go:build (amd64 && go1.17 && !go1.27) || (arm64 && go1.20 && !go1.27)
// +build amd64,go1.17,!go1.27 arm64,go1.20,!go1.27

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
	"math"
	"reflect"
	"sync"
	"testing"
)

func TestFastGenericMaterializesNode(t *testing.T) {
	for _, data := range []string{`{"a" : 1, "b" : [2, 3], "a": 4}`, `[1, {"x": -0, "s": "a\nb"}]`, `{}`, `[]`} {
		for _, useNumber := range []bool{false, true} {
			n, want := NewRaw(data), NewRaw(data)
			if err := want.checkRaw(); err != nil {
				t.Fatal(err)
			}
			var expected interface{}
			var err error
			if useNumber {
				expected, err = want.InterfaceUseNumber()
			} else {
				expected, err = want.Interface()
			}
			if err != nil {
				t.Fatal(err)
			}
			got, ok := n.fastGeneric(useNumber)
			if !ok || n.IsRaw() || !reflect.DeepEqual(got, expected) {
				t.Fatalf("fastGeneric(%q, %v) = %#v, %v; raw=%v; want %#v", data, useNumber, got, ok, n.IsRaw(), expected)
			}
			raw, err := n.Raw()
			wantRaw, wantErr := want.Raw()
			if err != nil || wantErr != nil || raw != wantRaw {
				t.Fatalf("Raw() = %q, %v; want %q, %v", raw, err, wantRaw, wantErr)
			}
		}
	}
}

func TestFastGenericNegativeZeroFastPath(t *testing.T) {
	// exercise the optdec fast path directly (bypassing the canonical path)
	n := NewRaw(`{"a":-0,"e":[-0.0]}`)
	v, ok := n.fastGeneric(false)
	if !ok {
		t.Fatalf("fastGeneric failed on raw object")
	}
	m := v.(map[string]interface{})
	if !math.Signbit(m["a"].(float64)) {
		t.Fatalf("fast path dropped -0 sign: %#v", m["a"])
	}
	if !math.Signbit(m["e"].([]interface{})[0].(float64)) {
		t.Fatalf("fast path dropped -0.0 sign: %#v", m["e"])
	}

	n = NewRaw(`{"a":-0,"e":[-0.0]}`)
	v, ok = n.fastGeneric(true)
	if !ok {
		t.Fatalf("fastGeneric(useNumber) failed on raw object")
	}
	if s := v.(map[string]interface{})["a"].(json.Number); s != "-0" {
		t.Fatalf("useNumber fast path: a = %q, want %q", s, "-0")
	}
}

// ConcurrentRead nodes retain the canonical locking and publication path.
func TestFastGenericConcurrentReadRace(t *testing.T) {
	src := `{"o":{"a":-0,"b":[1,2,{"c":3}]},"arr":[1,{"d":2}]}`
	s := NewSearcher(src)
	s.ConcurrentRead = true
	root, err := s.GetByPath()
	if err != nil {
		t.Fatalf("GetByPath: %v", err)
	}

	start := sync.RWMutex{}
	start.Lock()
	var wg sync.WaitGroup
	const N = 2000 // 3 goroutines each: stays under the race detector's 8128 cap
	for i := 0; i < N; i++ {
		ops := []func(){
			func() {
				n := root.GetByPath("o")
				if _, err := n.Interface(); err != nil {
					t.Error(err)
				}
			},
			func() { // same raw node: triggers parseRaw's write-lock'd assign
				n := root.GetByPath("o")
				_ = n.GetByPath("b", 2, "c")
			},
			func() { // second raw node, useNumber variant
				n := root.GetByPath("arr")
				if _, err := n.InterfaceUseNumber(); err != nil {
					t.Error(err)
				}
			},
		}
		for _, op := range ops {
			wg.Add(1)
			go func(op func()) {
				defer wg.Done()
				start.RLock()
				op()
			}(op)
		}
	}
	start.Unlock()
	wg.Wait()
}
