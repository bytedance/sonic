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

// Regression test for the _fastFindTab slot-collision regression reported in
// review: two root types hashing to the same direct-mapped slot used to evict
// each other on every lookup, so alternating decodes always missed the table,
// probed programCache and allocated a fresh _FastFindEntry. Slots are now
// first-wins, so the colliding type keeps using programCache and the
// steady-state lookup path must stop allocating.

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/bytedance/sonic/internal/rt"
)

// findSlotCollision returns two distinct struct types whose GoType hashes
// collide on the same _fastFindTab slot.
func findSlotCollision(t *testing.T) (*rt.GoType, *rt.GoType) {
	t.Helper()
	slots := make(map[uint32]*rt.GoType, 2*_FastFindSize)
	for i := 0; i < 1<<17; i++ {
		st := reflect.StructOf([]reflect.StructField{{
			Name: fmt.Sprintf("F%d", i),
			Type: reflect.TypeOf(int64(0)),
		}})
		vt := rt.UnpackType(st)
		h := vt.Hash & (_FastFindSize - 1)
		if prev, ok := slots[h]; ok {
			return prev, vt
		}
		slots[h] = vt
	}
	t.Fatal("no slot collision found among generated types")
	return nil, nil
}

func TestFindOrCompileSlotCollision(t *testing.T) {
	a, b := findSlotCollision(t)
	// warm both: populate programCache and (first-wins) the shared slot
	for _, vt := range []*rt.GoType{a, b} {
		if _, err := findOrCompile(vt); err != nil {
			t.Fatalf("findOrCompile: %v", err)
		}
	}
	// alternating decodes of two colliding types must not allocate once
	// warmed: without the first-wins store this thrashes at 2 allocs/iter.
	allocs := testing.AllocsPerRun(200, func() {
		if _, err := findOrCompile(a); err != nil {
			t.Fatal(err)
		}
		if _, err := findOrCompile(b); err != nil {
			t.Fatal(err)
		}
	})
	if allocs >= 1 {
		t.Fatalf("alternating colliding-type lookups allocate %v/op (want 0 after warm-up)", allocs)
	}
}

func TestFindOrCompileSlotHit(t *testing.T) {
	// a lone type must hit the direct-mapped slot without allocating
	st := reflect.StructOf([]reflect.StructField{{
		Name: "OnlyOne",
		Type: reflect.TypeOf(int64(0)),
	}})
	vt := rt.UnpackType(st)
	if _, err := findOrCompile(vt); err != nil {
		t.Fatalf("findOrCompile: %v", err)
	}
	allocs := testing.AllocsPerRun(200, func() {
		if _, err := findOrCompile(vt); err != nil {
			t.Fatal(err)
		}
	})
	if allocs >= 1 {
		t.Fatalf("slot hit allocates %v/op (want 0)", allocs)
	}
}
