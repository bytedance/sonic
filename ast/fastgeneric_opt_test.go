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

// These tests only run where the optdec fast path exists (same build
// constraint as fastgeneric_opt.go) and pin its declared observable side
// effect: a raw container node stays raw after Interface()/InterfaceUseNumber().

import (
	"encoding/json"
	"math"
	"sync"
	"testing"
)

func TestFastGenericNodeStaysRaw(t *testing.T) {
	for _, data := range []string{
		`{"a" : 1,  "b" : [ 2, 3 ]}`,
		`[ 1 , {"x":-0} ]`,
	} {
		n := NewRaw(data)
		if !n.IsRaw() {
			t.Fatalf("NewRaw(%q) is not raw", data)
		}
		rawBefore, err := n.Raw()
		if err != nil {
			t.Fatalf("Raw() before: %v", err)
		}
		if _, err := n.Interface(); err != nil {
			t.Fatalf("Interface(%q): %v", data, err)
		}
		// declared side effect: the node is NOT re-parsed by the fast path
		if !n.IsRaw() {
			t.Fatalf("node must stay raw after Interface(): %q", data)
		}
		rawAfter, err := n.Raw()
		if err != nil {
			t.Fatalf("Raw() after: %v", err)
		}
		if rawAfter != rawBefore {
			t.Fatalf("Raw() changed after Interface(): before %q, after %q", rawBefore, rawAfter)
		}

		// InterfaceUseNumber on a fresh raw node likewise stays raw
		m := NewRaw(data)
		if _, err := m.InterfaceUseNumber(); err != nil {
			t.Fatalf("InterfaceUseNumber(%q): %v", data, err)
		}
		if !m.IsRaw() {
			t.Fatalf("node must stay raw after InterfaceUseNumber(): %q", data)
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

	v, ok = n.fastGeneric(true)
	if !ok {
		t.Fatalf("fastGeneric(useNumber) failed on raw object")
	}
	if s := v.(map[string]interface{})["a"].(json.Number); s != "-0" {
		t.Fatalf("useNumber fast path: a = %q, want %q", s, "-0")
	}
}

// TestFastGenericConcurrentReadRace is an amplified -race regression test for
// the fastGeneric data race on ConcurrentRead nodes (round-3 review finding):
// fastGeneric used to read self.p/self.l without taking the node's read lock,
// while a concurrent lazy parse (parseRaw -> assign, under the write lock)
// rewrote those fields — a torn p/l pair could even build an out-of-bounds
// string. Interface()/InterfaceUseNumber() on the raw nodes must now follow
// the same rlock/runlock serialization as the other accessors.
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
			func() { // fast path: reads p/l (rlock'd) without forcing a parse
				n := root.GetByPath("o")
				if _, err := n.Interface(); err != nil {
					t.Error(err)
				}
			},
			func() { // same raw node: triggers parseRaw's write-lock'd assign
				n := root.GetByPath("o")
				_ = n.GetByPath("b", 2, "c")
			},
			func() { // second raw node, useNumber variant of the fast path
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
