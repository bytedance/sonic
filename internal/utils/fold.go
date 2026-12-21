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
		if name[i] >= utf8.RuneSelf {
			return strings.Map(foldRune, name)
		}
	}
	return strings.ToLower(name)
}

func foldRune(r rune) rune {
	// CJK Unified Ideographs have no case mappings.
	if r >= 0x4e00 && r <= 0x9fff {
		return r
	}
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

// LookupFolded avoids allocating a temporary string for short field names.
// The map lookup consumes the scratch bytes before this function returns.
func LookupFolded(index map[string]int, name string) (int, bool) {
	for i := 0; i < len(name); i++ {
		if c := name[i]; c >= utf8.RuneSelf || ('A' <= c && c <= 'Z') {
			return lookupFoldedKey(index, name, i)
		}
	}
	idx, ok := index[name]
	return idx, ok
}

func lookupFoldedKey(index map[string]int, name string, start int) (int, bool) {
	var buf [64]byte
	if len(name) > len(buf) {
		idx, ok := index[FoldName(name)]
		return idx, ok
	}
	n := copy(buf[:], name[:start])
	for i := start; i < len(name); {
		c := name[i]
		if c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[n] = c
			n++
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(name[i:])
		r = foldRune(r)
		// Keep the output no longer than the input, even for invalid UTF-8.
		if utf8.RuneLen(r) > size {
			idx, ok := index[FoldName(name)]
			return idx, ok
		}
		n += utf8.EncodeRune(buf[n:], r)
		i += size
	}
	idx, ok := index[string(buf[:n])]
	return idx, ok
}
