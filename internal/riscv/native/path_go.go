//go:build !sonic_compat && riscv64 && go1.21 && ((go1.26 && riscv64.rva22u64) || sonic_scalar)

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

package native

import (
	"reflect"

	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/riscv/native/kernels"
)

// GetByPath finds the raw value at path and returns its start, updating p to its
// end. A non-nil state machine selects structural validation of the target;
// unrelated values are skipped with the native fast traversal policy.
func GetByPath(s *string, p *int, path *[]interface{}, m *types.StateMachine) int {
	ret, end := getByPath(*s, *p, *path, m, m != nil)
	*p = end
	return ret
}

// GetByPathValidate finds the raw value at path and returns its start, updating
// p to its end, without escaping the path slice or eagerly pooling StateMachine.
func GetByPathValidate(src string, p *int, path []interface{}, validate bool) int {
	ret, end := getByPath(src, *p, path, nil, validate)
	*p = end
	return ret
}

// Keep traversal's cursor local across skipped values. The public wrapper
// publishes it once, including the precise cursor on failed path lookups.
func getByPath(src string, pos int, path []interface{}, m *types.StateMachine, validate bool) (int, int) {
	var block pathBlock
	for _, component := range path {
		var ch byte
		if uint(pos) < uint(len(src)) && src[pos] > ' ' {
			ch = src[pos]
			pos++
		} else if uint(pos+1) < uint(len(src)) && src[pos] == ' ' && src[pos+1] > ' ' {
			ch = src[pos+1]
			pos += 2
		} else {
			ch, pos = block.nextSlow(src, pos)
		}
		var key string
		var index int64
		var isKey bool
		switch v := component.(type) {
		case string:
			key = v
			isKey = true
		case int:
			index = int64(v)
		default:
			value := reflect.ValueOf(component)
			switch value.Kind() {
			case reflect.String:
				key = value.String()
				isKey = true
			case reflect.Int:
				index = value.Int()
			default:
				return pathError(pos, ch, types.ERR_UNSUPPORT_TYPE)
			}
		}
		if isKey {
			if ch != '{' {
				return pathError(pos, ch, types.ERR_INVALID_CHAR)
			}
			for {
				if uint(pos) < uint(len(src)) && src[pos] > ' ' {
					ch = src[pos]
					pos++
				} else {
					ch, pos = block.nextSlow(src, pos)
				}
				if ch == '}' {
					return pathError(pos, ch, types.ERR_NOT_FOUND)
				}
				if ch != '"' {
					return pathError(pos, ch, types.ERR_INVALID_CHAR)
				}
				var matched bool
				var err types.ParsingError
				pos, matched, err = block.matchKey(src, pos, key)
				if err != 0 {
					return -int(err), pos
				}
				if uint(pos) < uint(len(src)) && src[pos] > ' ' {
					ch = src[pos]
					pos++
				} else {
					ch, pos = block.nextSlow(src, pos)
				}
				if ch != ':' {
					return pathError(pos, ch, types.ERR_INVALID_CHAR)
				}
				if matched {
					break
				}
				// Match the existing path traversal: skip unselected fields
				// quickly, then require a comma or the enclosing object end.
				pos, _ = block.skipValue(src, pos)
				if uint(pos) < uint(len(src)) && src[pos] > ' ' {
					ch = src[pos]
					pos++
				} else {
					ch, pos = block.nextSlow(src, pos)
				}
				if ch == '}' {
					return pathError(pos, ch, types.ERR_NOT_FOUND)
				}
				if ch != ',' {
					return pathError(pos, ch, types.ERR_INVALID_CHAR)
				}
			}
		} else {
			if ch != '[' {
				return pathError(pos, ch, types.ERR_INVALID_CHAR)
			}
			if index < 0 {
				return pathError(pos, ch, types.ERR_UNSUPPORT_TYPE)
			}
			var err int
			pos, err = block.arrayIndex(src, pos, index)
			if err != 0 {
				return err, pos
			}
		}
	}
	if uint(pos+1) < uint(len(src)) && src[pos] == ' ' && src[pos+1] > ' ' {
		pos++
	}
	if !validate {
		end, ret := block.skipValue(src, pos)
		return ret, end
	}
	// Only strings and whitespace can reuse the path's string classifications.
	// Other targets enter their validator without an extra token probe.
	if len(path) != 0 && uint(pos) < uint(len(src)) {
		c := src[pos]
		if c == '"' || c <= ' ' {
			return block.validateTarget(src, pos, m)
		}
		if m == nil {
			switch c {
			case '1', '2', '3', '4', '5', '6', '7', '8', '9':
				p := pos + 1
				limit := p + 18
				if limit > len(src) {
					limit = len(src)
				}
				for p < limit && src[p]-'0' <= 9 {
					p++
				}
				if p == len(src) {
					return pos, p
				}
				if p < len(src) {
					switch src[p] {
					case ',', '}', ']', ' ', '\n', '\r', '\t':
						return pos, p
					}
				}
			case '0':
				if pos+1 == len(src) {
					return pos, pos + 1
				}
				switch src[pos+1] {
				case ',', '}', ']', ' ', '\n', '\r', '\t':
					return pos, pos + 1
				}
			case 't':
				if len(src)-pos >= 4 && src[pos+1:pos+4] == "rue" {
					return pos, pos + 4
				}
			case 'n':
				if len(src)-pos >= 4 && src[pos+1:pos+4] == "ull" {
					return pos, pos + 4
				}
			case 'f':
				if len(src)-pos >= 5 && src[pos+1:pos+5] == "alse" {
					return pos, pos + 5
				}
			}
		}
	}
	p := pos
	ret := ValidateOne(&src, &p, m, 0)
	return ret, p
}

// arrayIndex advances from an array's opening bracket to the requested value.
// Unselected values retain relaxed skipping; commas and the closing bracket
// are checked here before traversal returns to the next path component.
func (b *pathBlock) arrayIndex(src string, pos int, index int64) (int, int) {
	var ch byte
	if uint(pos) < uint(len(src)) && src[pos] > ' ' {
		ch = src[pos]
		pos++
	} else {
		ch, pos = b.nextSlow(src, pos)
	}
	if ch == ']' {
		ret, end := pathError(pos, ch, types.ERR_NOT_FOUND)
		return end, ret
	}
	if ch == 0 {
		return pos, -int(types.ERR_INVALID_CHAR)
	}
	pos--
	for ; index > 0; index-- {
		pos, _ = b.skipValue(src, pos)
		if uint(pos) < uint(len(src)) && src[pos] > ' ' {
			ch = src[pos]
			pos++
		} else {
			ch, pos = b.nextSlow(src, pos)
		}
		if ch == ']' {
			ret, end := pathError(pos, ch, types.ERR_NOT_FOUND)
			return end, ret
		}
		if ch != ',' {
			ret, end := pathError(pos, ch, types.ERR_INVALID_CHAR)
			return end, ret
		}
	}
	return pos, 0
}

func pathError(pos int, ch byte, err types.ParsingError) (int, int) {
	// Ordinary syntax errors identify the consumed delimiter. At EOF preserve
	// the bounded end cursor rather than moving it before the missing byte.
	if ch != 0 && pos > 0 {
		pos--
	}
	return -int(err), pos
}

// matchEscapedPathKey compares only the escapes reached before a mismatch.
// The complete string boundary was already checked by the path block scanner.
func matchEscapedPathKey(src string, key string, begin, end int) (int, bool, types.ParsingError) {
	contentEnd := end - 1
	var decoded [12]byte
	i, k := begin, 0
	for i < contentEnd && k < len(key) {
		if src[i] != '\\' {
			if src[i] != key[k] {
				return end, false, 0
			}
			i++
			k++
			continue
		}
		// Decode only the escape currently compared. Decoding the whole key
		// would incorrectly inspect bad escapes after the first mismatch.
		width := 2
		if i+1 < contentEnd && src[i+1] == 'u' {
			width = 6
			if i+8 <= contentEnd && (src[i+2] == 'd' || src[i+2] == 'D') &&
				(src[i+3] == '8' || src[i+3] == '9' || src[i+3] == 'a' || src[i+3] == 'A' || src[i+3] == 'b' || src[i+3] == 'B') &&
				src[i+6] == '\\' && src[i+7] == 'u' {
				width = 12
			}
		}
		if width > contentEnd-i {
			width = contentEnd - i
		}
		written, errorPos, err := kernels.Unquote(src[i:i+width], decoded[:width], 0)
		if err != 0 {
			var errPos int
			switch err {
			case types.ERR_INVALID_ESCAPE:
				errPos = i + 1
			case types.ERR_INVALID_CHAR:
				errPos = i + 2
				if errorPos >= 8 {
					errPos = i + 8
				}
			case types.ERR_INVALID_UNICODE:
				errPos = i + 6
				if width == 12 {
					errPos = i + 8
				}
			default:
				errPos = i + errorPos
			}
			if errPos > contentEnd {
				errPos = contentEnd
			}
			return errPos, false, err
		}
		if written > len(key)-k || string(decoded[:written]) != key[k:k+written] {
			return end, false, 0
		}
		i += width
		k += written
	}
	return end, i == contentEnd && k == len(key), 0
}
