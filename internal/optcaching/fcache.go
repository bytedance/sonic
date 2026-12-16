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

package caching

import (
	"strings"
	"unsafe"

	"github.com/bytedance/sonic/internal/resolver"
)

type entry struct {
	name string
	low  string // build-time folded name (comparison basis of the fold scan)
	f8   uint64 // first 8 bytes (exact key)
	l8   uint64 // last 8 bytes (exact key, valid for len >= 8)
	h    uint64 // foldHash(low), gate for the fold scan
	idx  int32  // returned on exact match (last-wins on duplicates)
	lo   int32  // returned on fold match (minimum idx of the same fold class)
}

type FieldCache struct {
	buckets [][]entry // bucketed by length; len(buckets) = maxLen+1
	uni     bool
	legacy  *mapFieldCache
}

func NewFieldCache(fields []resolver.FieldMeta) *FieldCache {
	for _, f := range fields {
		for i := 0; i < len(f.Name); i++ {
			if f.Name[i] >= 0x80 { // non-ASCII: fall back to the legacy Unicode-semantics implementation
				return &FieldCache{uni: true, legacy: newMapFieldCache(fields)}
			}
		}
	}

	maxLen := 0
	for _, f := range fields {
		if len(f.Name) > maxLen {
			maxLen = len(f.Name)
		}
	}

	c := &FieldCache{buckets: make([][]entry, maxLen+1)}
	pos := make(map[string]int, len(fields))   // name -> bucket slot (last-wins on duplicates)
	min := make(map[string]int32, len(fields)) // folded name -> minimum idx
	for i, f := range fields {
		n, lo := len(f.Name), strings.ToLower(f.Name)
		if v, ok := min[lo]; !ok || int32(i) < v {
			min[lo] = int32(i)
		}
		if j, ok := pos[f.Name]; ok {
			c.buckets[n][j].idx = int32(i)
			continue
		}
		e := entry{name: f.Name, low: lo, h: foldHash(lo), idx: int32(i)}
		if n >= 8 {
			e.f8, e.l8 = load64(f.Name), loadLast64(f.Name)
		}
		pos[f.Name] = len(c.buckets[n])
		c.buckets[n] = append(c.buckets[n], e)
	}
	for _, b := range c.buckets {
		for j := range b {
			b[j].lo = min[b[j].low]
		}
	}
	return c
}

func (c *FieldCache) Get(name string, caseSensitive bool) int {
	if c.uni {
		return c.legacy.Get(name, caseSensitive)
	}
	n := len(name)
	if n >= len(c.buckets) { // n > maxLen: exact match cannot hit
		if caseSensitive {
			return -1
		}
		// Unicode lowercase folding compresses a key by at most 3x
		// ('K' U+212A: 3 bytes -> 1 byte), so beyond 3*maxLen the folded
		// key is still longer than every field name — no bucket can hit.
		// ASCII keys never fold to a different length. Both checks are
		// cheap and keep this overrun path allocation-free.
		if n > 3*(len(c.buckets)-1) || !hasNonASCII(name) {
			return -1
		}
		return c.foldGet(name)
	}
	b := c.buckets[n]

	if n >= 8 {
		f, l := load64(name), loadLast64(name)
		if n <= 16 {
			// f8+l8 already cover the full name, skipping string comparison
			for i := range b {
				if b[i].f8 == f && b[i].l8 == l {
					return int(b[i].idx)
				}
			}
		} else {
			for i := range b {
				if b[i].f8 == f && b[i].l8 == l && b[i].name == name {
					return int(b[i].idx)
				}
			}
		}
	} else {
		for i := range b {
			if b[i].name == name {
				return int(b[i].idx)
			}
		}
	}

	if caseSensitive {
		return -1
	}
	// all-lowercase pure ASCII: fold match reduces to exact string match,
	// skipping both the fold-hash computation and the per-entry equalFold scan
	if has, ascii := hasUpperASCII(name); ascii && !has {
		for i := range b {
			if b[i].low == name {
				return int(b[i].lo)
			}
		}
		return -1
	}
	// fold-hash gate: one O(len) hash vs a per-entry byte-wise equalFold scan.
	// The hash only pays off when the bucket is big enough to scan — on small
	// buckets the extra foldHash costs more than the equalFold scan it saves
	// (measured on arm64: mixed-case fold +42%, long-name fold +103% with the
	// unconditional gate), so only large buckets take the gated scan.
	if len(b) > foldHashBucketMin {
		fh := foldHash(name)
		for i := range b {
			if b[i].h == fh && equalFold(b[i].low, name) {
				return int(b[i].lo)
			}
		}
	} else {
		for i := range b {
			if equalFold(b[i].low, name) {
				return int(b[i].lo)
			}
		}
	}
	// The raw bucket scan missed: only a non-ASCII key can still match,
	// because Unicode folding may change its byte length and the folded key
	// then belongs to a different bucket. ASCII misses are final — the
	// scans above already implement the complete ASCII fold semantics.
	if !hasNonASCII(name) {
		return -1
	}
	return c.foldGet(name)
}

// foldGet resolves a case-insensitive match for a key that contains
// non-ASCII bytes and whose raw bucket scan missed. Callers must have
// checked hasNonASCII(name). The key is folded first: Unicode lowercase
// folding can change the byte length ('K' U+212A -> "k"), so the folded key
// may belong to a different length bucket. Field names are ASCII here, so a
// folded key that is still non-ASCII cannot match; a folded lower-case ASCII
// key compares exactly against the build-time folded field names.
func (c *FieldCache) foldGet(name string) int {
	f := strings.ToLower(name)
	if hasNonASCII(f) || len(f) >= len(c.buckets) {
		return -1
	}
	for i := range c.buckets[len(f)] {
		if c.buckets[len(f)][i].low == f {
			return int(c.buckets[len(f)][i].lo)
		}
	}
	return -1
}

// hasNonASCII reports whether s contains a byte >= 0x80, i.e. a key that
// needs Unicode folding before it can match an ASCII field name.
func hasNonASCII(s string) bool {
	for len(s) >= 8 {
		if load64(s)&0x8080808080808080 != 0 {
			return true
		}
		s = s[8:]
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// foldHashBucketMin is the bucket size at or below which the fold scan skips
// the fold-hash gate and compares directly with equalFold.
const foldHashBucketMin = 8

// foldHash computes the case-folded (ASCII A-Z → a-z) FNV-1a hash of s.
// Used as a cheap integer gate before the per-entry equalFold scan.
func foldHash(s string) uint64 {
	const (
		offset64 uint64 = 14695981039346656037
		prime64  uint64 = 1099511628211
	)
	h := offset64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		h ^= uint64(c)
		h *= prime64
	}
	return h
}

// hasUpperASCII reports (hasUppercase, isPureASCII) for s.
func hasUpperASCII(s string) (has bool, ok bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			return true, true
		}
		if c >= 0x80 {
			return false, false
		}
	}
	return false, true
}

// equalFold reports whether low and s are ASCII case-insensitively equal.
// Callers guarantee equal lengths (same bucket); the defensive check is kept.
func equalFold(low, s string) bool {
	if len(low) != len(s) {
		return false
	}
	for i := 0; i < len(low); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != low[i] {
			return false
		}
	}
	return true
}

type strHdr struct {
	data unsafe.Pointer
	len  int
}

func load64(s string) uint64 { return *(*uint64)((*strHdr)(unsafe.Pointer(&s)).data) }

func loadLast64(s string) uint64 {
	return *(*uint64)(unsafe.Add((*strHdr)(unsafe.Pointer(&s)).data, len(s)-8))
}

// ---- non-ASCII fallback ----

type mapFieldCache struct {
	caseSensitive   map[string]int
	caseInsensitive map[string]int
}

func newMapFieldCache(fields []resolver.FieldMeta) *mapFieldCache {
	f := &mapFieldCache{
		caseSensitive:   make(map[string]int, len(fields)),
		caseInsensitive: make(map[string]int, len(fields)),
	}
	for i, field := range fields {
		f.caseSensitive[field.Name] = i
		lo := strings.ToLower(field.Name)
		if v, ok := f.caseInsensitive[lo]; !ok || i < v {
			f.caseInsensitive[lo] = i
		}
	}
	return f
}

func (f *mapFieldCache) Get(name string, caseSensitive bool) int {
	if idx, ok := f.caseSensitive[name]; ok {
		return idx
	}
	if !caseSensitive {
		if idx, ok := f.caseInsensitive[strings.ToLower(name)]; ok {
			return idx
		}
	}
	return -1
}
