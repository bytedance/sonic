//go:build riscv64 && go1.21 && (sonic_compat || (!(go1.26 && riscv64.rva22u64) && !sonic_scalar))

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

package utf8

import (
	"unicode/utf8"

	"github.com/bytedance/sonic/internal/riscv/rt"
)

// ValidateFallback validates UTF-8 encoded bytes using standard library.
// This is used when native UTF-8 validation is not available.
func Validate(src []byte) bool {
	return utf8.Valid(src)
}

// ValidateStringFallback validates UTF-8 encoded string using standard library.
// This is used when native UTF-8 validation is not available.
func ValidateString(src string) bool {
	return utf8.Valid(rt.Str2Mem(src))
}

// CorrectWith replaces each invalid UTF-8 byte in src with repl and appends to dst.
func CorrectWith(dst []byte, src []byte, repl string) []byte {
	start := 0
	for i := 0; i < len(src); {
		if src[i] < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRune(src[i:])
		if r == utf8.RuneError && size == 1 {
			dst = append(dst, src[start:i]...)
			dst = append(dst, repl...)
			i++
			start = i
			continue
		}
		i += size
	}
	if start < len(src) {
		dst = append(dst, src[start:]...)
	}
	return dst
}
