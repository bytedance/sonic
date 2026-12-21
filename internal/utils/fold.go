package utils

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// FoldName maps field names in the same Unicode simple-fold class to
// the same key. Keep lowercase ASCII keys unchanged for cache lookups.
func FoldName(name string) string {
	for i := 0; i < len(name); i++ {
		if c := name[i]; c >= utf8.RuneSelf || ('A' <= c && c <= 'Z') {
			return strings.Map(foldRune, name)
		}
	}
	return name
}

func foldRune(r rune) rune {
	// SimpleFold visits the class in ascending order and wraps to its minimum.
	if r >= utf8.RuneSelf {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				r = next
				break
			}
			r = next
		}
	}
	if 'A' <= r && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}
