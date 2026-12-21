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
