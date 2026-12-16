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
	"math/rand"
	"testing"

	"github.com/bytedance/sonic/internal/resolver"
)

var fieldNames = []string{
	"user_id", "aweme_id", "desc", "create_time", "author", "statistics",
	"video", "music", "cha_list", "text_extra", "duration", "cover",
	"title", "share_url", "is_long_video", "item_id", "group_id",
	"comment_count", "digg_count", "share_count",
}

func fieldsOf(n []string) []resolver.FieldMeta {
	out := make([]resolver.FieldMeta, len(n))
	for i, s := range n {
		out[i] = resolver.FieldMeta{Name: s}
	}
	return out
}

func TestParity(t *testing.T) {
	sets := [][]string{
		fieldNames,
		{"ID", "Id", "id", "Name", "name", "URL", "url", "a", "", "AbC"},
		{"UserName", "username", "USERNAME", "user_name"},
		{"dup", "dup", "dup2", "dup", "x"},
		{"a", "bb", "ccc", "dddd", "eeeee", "ffffff", "ggggggg", "hhhhhhhh",
			"iiiiiiiii", "jjjjjjjjjj", "kkkkkkkkkkk", "llllllllllll",
			"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaXaaaaaaaaaaaaaaa"},
		// ASCII field names that only match after Unicode folding, plus
		// multi-byte names of every bucket size.
		{"K", "Kelvin", "Name", "user_id"},
		{"K", "k", "Kelvin", "ab", "abc", "abcd"},
		// maxLen = 1, 3*maxLen = 3: probes below floor the raw length on
		// the 3x-folding bound ("K" = 3 bytes, "KK" = 6 > 3*maxLen).
		{"K"},
	}
	probes := append([]string{}, fieldNames...)
	probes = append(probes, "ID", "Id", "id", "URL", "url", "UserName", "username",
		"USERNAME", "user_name", "", "a", "ab", "dup", "dup2", "x", "unknown_field_xyz")
	// Non-ASCII keys: Unicode lowercase folding changes the byte length
	// ('K' U+212A -> "k"), which a pre-fold length check would drop.
	probes = append(probes, "\u212a", "\u212aELVIN", "kelvin\u212a", "\u212b",
		"\u0130", "\u017f", "\u00c4", "\u212a\u212a", "user_\u212a",
		"\u212aame", "\u212a\u212a\u212a")
	const alpha = "abcdefghijklmnopqrstuvwxyz_0123456789ABCDEFGHIJ"
	r := rand.New(rand.NewSource(11))
	for i := 0; i < 3000; i++ {
		n := r.Intn(40)
		b := make([]byte, n)
		for j := range b {
			b[j] = alpha[r.Intn(len(alpha))]
		}
		probes = append(probes, string(b))
	}
	for _, set := range sets {
		old := newMapFieldCache(fieldsOf(set))
		fast := NewFieldCache(fieldsOf(set))
		for _, p := range probes {
			for _, cs := range []bool{false, true} {
				if got, want := fast.Get(p, cs), old.Get(p, cs); got != want {
					t.Fatalf("set=%v key=%q cs=%v: new=%d old=%d", set, p, cs, got, want)
				}
			}
		}
	}
}

func BenchmarkHit(b *testing.B) {
	f := NewFieldCache(fieldsOf(fieldNames))
	key := "create_time"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if f.Get(key, false) < 0 {
			b.Fatal("miss")
		}
	}
}

func BenchmarkHitOld(b *testing.B) {
	f := newMapFieldCache(fieldsOf(fieldNames))
	key := "create_time"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if f.Get(key, false) < 0 {
			b.Fatal("miss")
		}
	}
}

func BenchmarkMiss(b *testing.B) {
	f := NewFieldCache(fieldsOf(fieldNames))
	key := "unknown_field_xyz"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = f.Get(key, false)
	}
}

func BenchmarkInsensitive(b *testing.B) {
	f := NewFieldCache(fieldsOf(fieldNames))
	key := "Create_Time"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if f.Get(key, false) < 0 {
			b.Fatal("miss")
		}
	}
}

func BenchmarkInsensitiveOld(b *testing.B) {
	f := newMapFieldCache(fieldsOf(fieldNames))
	key := "Create_Time"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if f.Get(key, false) < 0 {
			b.Fatal("miss")
		}
	}
}

func BenchmarkShortHit(b *testing.B) {
	f := NewFieldCache(fieldsOf([]string{"id", "uid", "aid", "cid", "sid", "gid", "mid", "tid"}))
	key := "cid"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if f.Get(key, false) < 0 {
			b.Fatal("miss")
		}
	}
}

func BenchmarkParallel(b *testing.B) {
	f := NewFieldCache(fieldsOf(fieldNames))
	key := "create_time"
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if f.Get(key, false) < 0 {
				b.Fatal("miss")
			}
		}
	})
}

// TestFoldMaxLenBoundary pins the 3*maxLen overrun shortcut: Unicode folding
// shortens a key by at most 3x ('K' U+212A: 3 bytes -> 1), so a raw key
// longer than 3*maxLen can never fold onto a field name, while a key of
// exactly 3*maxLen still can.
func TestFoldMaxLenBoundary(t *testing.T) {
	set := fieldsOf([]string{"K"}) // maxLen = 1 -> 3*maxLen = 3
	old := newMapFieldCache(set)
	fast := NewFieldCache(set)
	cases := []struct {
		key string
		cs  bool
	}{
		{"\u212a", false},             // 3 bytes = 3*maxLen: folds to "k", hits
		{"\u212a\u212a", false},       // 6 bytes > 3*maxLen: cannot hit
		{"\u212a\u212a\u212a", false}, // 9 bytes > 3*maxLen: cannot hit
		{"aaaa", false},               // ASCII overrun: cannot hit
		{"aaaa", true},                // case-sensitive identical
	}
	for _, c := range cases {
		got, want := fast.Get(c.key, c.cs), old.Get(c.key, c.cs)
		if got != want {
			t.Fatalf("key=%q cs=%v: fast=%d old=%d", c.key, c.cs, got, want)
		}
	}
	if fast.Get("\u212a", false) != 0 {
		t.Fatal("3-byte Kelvin key must fold to field K")
	}
}
