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

package caching

// These tests pin the fold-scan semantics across the foldHashBucketMin
// threshold: buckets at or below it skip the fold-hash gate, larger buckets
// are gated by foldHash — both paths must produce identical results.

import (
	"strings"
	"testing"
)

// foldFieldSet builds a field-name set where the bucket for names of length
// n has exactly size entries (all distinct names of that length).
func foldFieldSet(t *testing.T, n, size int) []string {
	t.Helper()
	seed := "fold"
	for len(seed) < n-2 {
		seed += "x"
	}
	if len(seed) > n-2 {
		t.Fatalf("cannot build distinct %d-byte names", n)
	}
	names := make([]string, size)
	for i := range names {
		names[i] = seed + string(rune('a'+i%26)) + string(rune('a'+i/26))
		if len(names[i]) != n {
			t.Fatalf("generated name %q has len %d, want %d", names[i], len(names[i]), n)
		}
	}
	return names
}

func TestFieldCacheFoldAcrossThreshold(t *testing.T) {
	for _, size := range []int{
		1, foldHashBucketMin - 1, foldHashBucketMin,
		foldHashBucketMin + 1, foldHashBucketMin * 3,
	} {
		names := foldFieldSet(t, 9, size) // length-9 bucket (fold scan applies)
		c := NewFieldCache(fieldsOf(names))
		for i, name := range names {
			// exact hit (case-sensitive) — last-wins on duplicates is N/A here
			if got := c.Get(name, true); got != i {
				t.Fatalf("size=%d: Get(%q, sensitive) = %d, want %d", size, name, got, i)
			}
			// case variants must fold to the same entry regardless of threshold
			for _, probe := range []string{strings.ToUpper(name), "FOLD" + name[4:]} {
				if got := c.Get(probe, false); got != i {
					t.Fatalf("size=%d: Get(%q, insensitive) = %d, want %d", size, probe, got, i)
				}
			}
		}
		// misses
		if got := c.Get("zzzzzzzzz", false); got != -1 {
			t.Fatalf("size=%d: fold miss returned %d", size, got)
		}
		if got := c.Get("zzzzzzzzz", true); got != -1 {
			t.Fatalf("size=%d: sensitive miss returned %d", size, got)
		}
	}
}

func TestFieldCacheFoldThresholdBuckets(t *testing.T) {
	// build one cache containing both a short bucket (<= foldHashBucketMin)
	// and a long bucket (> foldHashBucketMin) and verify both scan paths
	short := foldFieldSet(t, 9, foldHashBucketMin)   // direct equalFold scan
	long := foldFieldSet(t, 10, foldHashBucketMin+3) // fold-hash gated scan
	set := append(append([]string{}, short...), long...)
	c := NewFieldCache(fieldsOf(set))
	for i, name := range set {
		if got := c.Get(strings.ToUpper(name), false); got != i {
			t.Fatalf("fold Get(%q) = %d, want %d", strings.ToUpper(name), got, i)
		}
		if got := c.Get(name, true); got != i {
			t.Fatalf("exact Get(%q) = %d, want %d", name, got, i)
		}
	}
}

func TestFieldCacheLongName8ByteKeys(t *testing.T) {
	// names >= 8 bytes exercise the f8/l8 exact-key comparisons, including
	// the n<=16 (full coverage by f8+l8) and n>16 (string compare) subpaths
	set := []string{"field_aaa", "field_bbb", "fieldLongName_With_More_Than_16", "fieldLongName_Other_16X"}
	c := NewFieldCache(fieldsOf(set))
	for i, name := range set {
		if got := c.Get(name, true); got != i {
			t.Fatalf("Get(%q) = %d, want %d", name, got, i)
		}
		if got := c.Get(name+"x", true); got != -1 {
			t.Fatalf("Get(%q+) = %d, want -1", name, got)
		}
	}
	// 8-byte prefix collision but different tails must not cross-match
	if got := c.Get("field_aaaBBB", true); got != -1 {
		t.Fatalf("prefix-colliding probe matched entry %d", got)
	}
}
