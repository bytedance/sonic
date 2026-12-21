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
	for _, name := range []string{"", "UserID", "abcΣς", "字段", "ſΣK", "µ", "\xff", strings.Repeat("A", 64), strings.Repeat("K", 65), strings.Repeat("a", 63) + "\xff"} {
		index := map[string]int{FoldName(name): 1}
		if i, ok := LookupFolded(index, name); !ok || i != 1 {
			t.Errorf("missed %q", name)
		}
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
