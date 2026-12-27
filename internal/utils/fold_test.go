package utils

import (
	"strings"
	"testing"
	"unicode"
)

func TestFoldName(t *testing.T) {
	for _, name := range []string{"user_id", "UserID", "ſample", "Σςσ", "İ", "ı", "Key", "µ", "字段"} {
		folded := FoldName(name)
		if !strings.EqualFold(name, folded) {
			t.Errorf("FoldName(%q) = %q, outside its fold class", name, folded)
		}
	}
	// Each step in a simple-fold cycle must yield the same lookup key.
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if next := unicode.SimpleFold(r); next != r && FoldName(string(r)) != FoldName(string(next)) {
			t.Fatalf("different keys for %U and %U", r, next)
		}
	}
}

func TestLookupFolded(t *testing.T) {
	exactCases := []struct {
		key  string
		name string
	}{
		{"", ""},
		{"userid", "UserID"},
		{"abc\u0393", "abcγ"},
		{"abc\u03a3\u03a3", "abcΣς"},
		{"字段", "字段"},
		{"s\u03a3k", "ſΣK"},
		{"\u00b5", "Μ"},
		{"\ufffd", "\xff"},
		{"\ufffd", "\ufffd"},
		{strings.Repeat("a", 64), strings.Repeat("A", 64)},
		{strings.Repeat("k", 65), strings.Repeat("K", 65)},
		{strings.Repeat("a", 63) + "\ufffd", strings.Repeat("a", 63) + "\xff"},
	}
	for _, tc := range exactCases {
		if got := FoldName(tc.name); got != tc.key {
			t.Errorf("FoldName(%q) = %q, want %q", tc.name, got, tc.key)
		}
		index := map[string]int{tc.key: 1}
		if i, ok := LookupFolded(index, tc.name); !ok || i != 1 {
			t.Errorf("LookupFolded missed %q (key %q)", tc.name, tc.key)
		}
	}
	if _, ok := LookupFolded(map[string]int{"i": 1}, "İ"); ok {
		t.Fatal("dotted I must not match ASCII i")
	}
}

func BenchmarkLookupFolded(b *testing.B) {
	index := map[string]int{"userid": 1, "字段": 1}
	for _, name := range []string{"userid", "USERID", "userId", "uſerID", "字段"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if id, ok := LookupFolded(index, name); !ok || id != 1 {
					b.Fatal(name)
				}
			}
		})
	}
}
