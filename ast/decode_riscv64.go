//go:build riscv64 && go1.21

/*
 * Copyright 2022 ByteDance Inc.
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

package ast

import (
	"encoding/base64"
	"encoding/binary"
	"math/bits"
	"strconv"
	"unsafe"

	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/riscv/native/number"
	"github.com/bytedance/sonic/internal/riscv/utils"
	"github.com/bytedance/sonic/unquote"
)

var bytesNull = []byte("null")

const (
	strNull     = "null"
	bytesTrue   = "true"
	bytesFalse  = "false"
	bytesObject = "{}"
	bytesArray  = "[]"
)

func skipBlank(src string, pos int) int {
	se := len(src)
	if pos >= se {
		return -int(types.ERR_EOF)
	}
	if !utils.IsSpace(src[pos]) {
		return pos
	}
	base := unsafe.Pointer(unsafe.StringData(src))
	sp := pos + 1
	for se-sp >= 8 {
		d := binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(base, sp))[:]) ^ 0x2020202020202020
		if d == 0 {
			sp += 8
			continue
		}
		sp += bits.TrailingZeros64(d) >> 3
		if src[sp] > ' ' {
			return sp
		}
		break
	}
	for sp < se {
		if !utils.IsSpace(src[sp]) {
			break
		}
		sp++
	}
	if sp >= se {
		return -int(types.ERR_EOF)
	}
	return sp
}

func decodeNull(src string, pos int) (ret int) {
	ret = pos + 4
	if ret > len(src) {
		return -int(types.ERR_EOF)
	}
	if src[pos:ret] == strNull {
		return ret
	} else {
		return -int(types.ERR_INVALID_CHAR)
	}
}

func decodeTrue(src string, pos int) (ret int) {
	ret = pos + 4
	if ret > len(src) {
		return -int(types.ERR_EOF)
	}
	if src[pos:ret] == bytesTrue {
		return ret
	} else {
		return -int(types.ERR_INVALID_CHAR)
	}

}

func decodeFalse(src string, pos int) (ret int) {
	ret = pos + 5
	if ret > len(src) {
		return -int(types.ERR_EOF)
	}
	if src[pos:ret] == bytesFalse {
		return ret
	}
	return -int(types.ERR_INVALID_CHAR)
}

func decodeString(src string, pos int) (ret int, v string) {
	ret, ep := skipString(src, pos)
	if ep == -1 {
		if ret < 0 {
			return ret, ""
		}
		return ret, src[pos+1 : ret-1]
	}

	result, err := unquote.String(src[pos:ret])
	if err != 0 {
		return -int(types.ERR_INVALID_CHAR), ""
	}

	return ret, result
}

func decodeBinary(src string, pos int) (ret int, v []byte) {
	var vv string
	ret, vv = decodeString(src, pos)
	if ret < 0 {
		return ret, nil
	}
	var err error
	v, err = base64.StdEncoding.DecodeString(vv)
	if err != nil {
		return -int(types.ERR_INVALID_CHAR), nil
	}
	return ret, v
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func decodeInt64(src string, pos int) (ret int, v int64, err error) {
	se := len(src)
	if pos >= se {
		return -int(types.ERR_EOF), 0, nil
	}
	sp := pos
	if src[sp] == '-' {
		sp++
	}
	if sp == se {
		return -int(types.ERR_EOF), 0, nil
	}

	for ; sp < se; sp++ {
		if !isDigit(src[sp]) {
			break
		}
	}

	if sp < se {
		if c := src[sp]; c == '.' || c == 'e' || c == 'E' {
			return -int(types.ERR_INVALID_NUMBER_FMT), 0, nil
		}
	}

	ret = sp
	vv := src[pos:ret]

	v, err = strconv.ParseInt(vv, 10, 64)
	if err != nil {
		//NOTICE: allow overflow here
		if err.(*strconv.NumError).Err == strconv.ErrRange {
			return ret, 0, err
		}
		return -int(types.ERR_INVALID_CHAR), 0, err
	}

	return ret, v, nil
}

func isNumberChars(c byte) bool {
	return (c >= '0' && c <= '9') || c == '+' || c == '-' || c == 'e' || c == 'E' || c == '.'
}

func decodeFloat64(src string, pos int) (ret int, v float64, err error) {
	se := len(src)
	if pos >= se {
		return -int(types.ERR_EOF), 0, nil
	}
	sp := pos
	if src[sp] == '-' {
		sp++
	}
	if sp == se {
		return -int(types.ERR_EOF), 0, nil
	}

	for ; sp < se; sp++ {
		if !isNumberChars(src[sp]) {
			break
		}
	}

	ret = sp
	vv := src[pos:ret]

	v, err = number.ParseGoFloat64(vv)
	if err != nil {
		//NOTICE: allow overflow here
		if err.(*strconv.NumError).Err == strconv.ErrRange {
			return ret, 0, err
		}
		return -int(types.ERR_INVALID_CHAR), 0, err
	}

	return ret, v, nil
}

func decodeValue(src string, pos int, skipnum bool) (ret int, v types.JsonState) {
	pos = skipBlank(src, pos)
	if pos < 0 {
		return pos, types.JsonState{Vt: types.ValueType(pos)}
	}
	switch c := src[pos]; c {
	case 'n':
		ret = decodeNull(src, pos)
		if ret < 0 {
			return ret, types.JsonState{Vt: types.ValueType(ret)}
		}
		return ret, types.JsonState{Vt: types.V_NULL}
	case '"':
		var ep int
		ret, ep = skipString(src, pos)
		if ret < 0 {
			return ret, types.JsonState{Vt: types.ValueType(ret)}
		}
		return ret, types.JsonState{Vt: types.V_STRING, Iv: int64(pos + 1), Ep: ep}
	case '{':
		return pos + 1, types.JsonState{Vt: types.V_OBJECT}
	case '[':
		return pos + 1, types.JsonState{Vt: types.V_ARRAY}
	case 't':
		ret = decodeTrue(src, pos)
		if ret < 0 {
			return ret, types.JsonState{Vt: types.ValueType(ret)}
		}
		return ret, types.JsonState{Vt: types.V_TRUE}
	case 'f':
		ret = decodeFalse(src, pos)
		if ret < 0 {
			return ret, types.JsonState{Vt: types.ValueType(ret)}
		}
		return ret, types.JsonState{Vt: types.V_FALSE}
	case '-', '+', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if skipnum {
			ret = skipNumber(src, pos)
			if ret >= 0 {
				return ret, types.JsonState{Vt: types.V_DOUBLE, Iv: 0, Ep: pos}
			} else {
				return ret, types.JsonState{Vt: types.ValueType(ret)}
			}
		} else {
			var iv int64
			ret, iv, _ = decodeInt64(src, pos)
			if ret >= 0 {
				return ret, types.JsonState{Vt: types.V_INTEGER, Iv: iv, Ep: pos}
			} else if ret != -int(types.ERR_INVALID_NUMBER_FMT) {
				return ret, types.JsonState{Vt: types.ValueType(ret)}
			}
			var fv float64
			ret, fv, _ = decodeFloat64(src, pos)
			if ret >= 0 {
				return ret, types.JsonState{Vt: types.V_DOUBLE, Dv: fv, Ep: pos}
			} else {
				return ret, types.JsonState{Vt: types.ValueType(ret)}
			}
		}

	default:
		return -int(types.ERR_INVALID_CHAR), types.JsonState{Vt: -types.ValueType(types.ERR_INVALID_CHAR)}
	}
}

func skipNumber(src string, pos int) (ret int) {
	return utils.SkipNumber(src, pos)
}

const (
	scanByteOnes     uint64 = 0x0101010101010101
	scanByteHighBits uint64 = 0x8080808080808080
)

func skipString(src string, pos int) (ret int, ep int) {
	se := len(src)
	if pos+1 >= se {
		return -int(types.ERR_EOF), -1
	}
	if src[pos] != '"' {
		return -int(types.ERR_INVALID_CHAR), -1
	}
	base := unsafe.Pointer(unsafe.StringData(src))
	sp := pos + 1
	ep = -1

	// Scan bounded words; dense escapes back off between word probes.
stringWords:
	for sp < se && se-sp >= 8 {
		// Little-endian loads put the earliest byte in the lowest bits.
		x := binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(base, sp))[:])
		b := x ^ ('\\' * scanByteOnes)
		if (b-scanByteOnes)&^b&scanByteHighBits == 0 {
			q := x ^ ('"' * scanByteOnes)
			mask := (q - scanByteOnes) &^ q & scanByteHighBits
			// Borrowing may mark later bytes too, but the first match is exact.
			if mask != 0 {
				return sp + (bits.TrailingZeros64(mask) >> 3) + 1, ep
			}
			sp += 8
			continue
		}
		goto stringEscaped
	}
	for sp < se {
		c := src[sp]
		if c == '\\' {
			if ep == -1 {
				ep = sp
			}
			sp += 2
			continue
		}
		sp++
		if c == '"' {
			return sp, ep
		}
	}

	goto stringEOF
stringEscaped:
	{
		// Retry after 8 bytes, then 16, 32, 64 and at most 128 on dense escapes.
		step := 8
		for sp < se {
			stop := se
			if se-sp > step {
				stop = sp + step
			}
			for sp < stop {
				c := src[sp]
				if c == '\\' {
					if ep == -1 {
						ep = sp
					}
					sp += 2
					continue
				}
				sp++
				if c == '"' {
					return sp, ep
				}
			}
			if sp < se && se-sp >= 8 {
				x := binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(base, sp))[:])
				b := x ^ ('\\' * scanByteOnes)
				if (b-scanByteOnes)&^b&scanByteHighBits == 0 {
					goto stringWords
				}
			}
			if step < 128 {
				step *= 2
			}
		}
	}
stringEOF:
	// not found the closed quote until EOF
	return -int(types.ERR_EOF), -1
}

func skipPair(src string, pos int, lchar byte, rchar byte) (ret int) {
	se := len(src)
	if pos+1 >= se {
		return -int(types.ERR_EOF)
	}
	if src[pos] != lchar {
		return -int(types.ERR_INVALID_CHAR)
	}
	base := unsafe.Pointer(unsafe.StringData(src))
	sp := pos + 1
	nbrace := 1
	// Machine-word state avoids byte-width normalization in hot loops.
	inquote := uint(0)
	// Consume firstSlash before retrying word scanning.
	var firstSlash int

	lword, rword := uint64(lchar)*scanByteOnes, uint64(rchar)*scanByteOnes
	// Backslashes enter scalar recovery, which periodically retries word scanning.
scanWords:
	for sp < se && se-sp >= 8 {
		// Little-endian loads put the earliest byte in the lowest bits.
		x := binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(base, sp))[:])
		b := x ^ ('\\' * scanByteOnes)
		if (b-scanByteOnes)&^b&scanByteHighBits == 0 {
			q := x ^ ('"' * scanByteOnes)
			// Only existence matters here: do not enumerate quote candidates.
			quotes := (q - scanByteOnes) &^ q & scanByteHighBits
			if inquote != 0 && quotes == 0 {
				sp += 8
				continue
			}
			l, r := x^lword, x^rword
			mask := ((l-scanByteOnes)&^l | (r-scanByteOnes)&^r) & scanByteHighBits
			// Without delimiters, only the parity of the quote count matters.
			// Keep the common no-event path free of exact-mask work.
			if mask == 0 {
				if quotes != 0 {
					// Unlike the subtract-and-mask idiom, this exact mask has
					// no borrow-generated hits that could change quote parity.
					const lo uint64 = 0x7f7f7f7f7f7f7f7f
					exact := ^(((q & lo) + lo) | q | lo)
					inquote ^= uint(bits.OnesCount64(exact)) & 1
				}
				sp += 8
				continue
			}
			if quotes != 0 {
				const lo uint64 = 0x7f7f7f7f7f7f7f7f
				quotes = ^(((q & lo) + lo) | q | lo)
				// Prefix parity marks the bytes inside a string after each
				// quote. Carry the last byte's state into the next word.
				inside := quotes
				inside ^= inside << 8
				inside ^= inside << 16
				inside ^= inside << 32
				inside ^= 0 - uint64(inquote)
				inquote = uint(inside >> 63)
				// Ignore delimiters inside strings and the quote bytes.
				mask &^= inside | quotes
			}
			// Delimiter masks can still contain borrow-generated hits.
			// Verify each byte and stop at the first balanced close.
			for mask != 0 {
				shift := uint(bits.TrailingZeros64(mask)) & 56
				c := byte(x >> shift)
				mask &= mask - 1
				if c == lchar {
					nbrace++
				} else if c == rchar {
					nbrace--
					if nbrace == 0 {
						return sp + int(shift>>3) + 1
					}
				}
			}
			sp += 8
			continue
		}
		// Locate the first slash only after the existence test succeeds. Use
		// an exact mask here so the escape-free test stays an existence test.
		const lo uint64 = 0x7f7f7f7f7f7f7f7f
		slashes := ^(((b & lo) + lo) | b | lo)
		firstSlash = sp + (bits.TrailingZeros64(slashes) >> 3)
		goto scanEscaped
	}
	// A partial word or a final recovery window uses the terminal scalar
	// loop, which does not carry the escape-recovery state.
pairTail:
	for sp < se {
		c := src[sp]
		if c == '\\' {
			sp += 2
			continue
		} else if c == '"' {
			inquote ^= 1
		} else if inquote == 0 {
			if c == lchar {
				nbrace++
			} else if c == rchar {
				nbrace--
				if nbrace == 0 {
					return sp + 1
				}
			}
		}
		sp++
	}

	return -int(types.ERR_INVALID_CHAR)

scanEscaped:
	{
		if inquote != 0 {
			goto escapedString
		}
	escapedOutside:
		for sp < se {
			c := src[sp]
			sp++
			if c == '\\' {
				sp++
				continue
			}
			if c == '"' {
				inquote = 1
				goto escapedString
			}
			if c == lchar {
				nbrace++
			} else if c == rchar {
				nbrace--
				if nbrace == 0 {
					return sp
				}
			}
		}
		goto escapedEOF

	escapedString:
		{
			// Scan one word before retrying so a slash in its last lane is
			// consumed. Back off when escapes remain dense.
			step := 8
			// Keep eight probe bytes even if an escape crosses stop.
			for sp < se && se-sp > step+8 {
				stop := sp + step
				for sp < stop {
					c := src[sp]
					sp++
					if c == '\\' {
						sp++
						continue
					}
					if c == '"' {
						goto escapedStringClose
					}
				}
				x := binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(base, sp))[:])
				b := x ^ ('\\' * scanByteOnes)
				if (b-scanByteOnes)&^b&scanByteHighBits == 0 {
					// Consume the already-loaded probe word before resuming.
					q := x ^ ('"' * scanByteOnes)
					if (q-scanByteOnes)&^q&scanByteHighBits != 0 {
						// Form the position mask only after finding a quote.
						const lo uint64 = 0x7f7f7f7f7f7f7f7f
						mask := ^(((q & lo) + lo) | q | lo)
						sp += (bits.TrailingZeros64(mask) >> 3) + 1
						goto escapedStringClose
					}
					sp += 8
					goto escapedStringWords
				}
				if step < 128 {
					step *= 2
				}
			}
			goto pairTail
		}
	escapedStringWords:
		for sp < se && se-sp >= 8 {
			x := binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(base, sp))[:])
			b := x ^ ('\\' * scanByteOnes)
			if (b-scanByteOnes)&^b&scanByteHighBits != 0 {
				goto escapedString
			}
			q := x ^ ('"' * scanByteOnes)
			if (q-scanByteOnes)&^q&scanByteHighBits != 0 {
				// Form the position mask only after finding a quote.
				const lo uint64 = 0x7f7f7f7f7f7f7f7f
				mask := ^(((q & lo) + lo) | q | lo)
				sp += (bits.TrailingZeros64(mask) >> 3) + 1
				goto escapedStringClose
			}
			sp += 8
		}
		goto escapedString
	escapedStringClose:
		inquote = 0
		// Only retry after consuming the backslash that triggered recovery.
		if sp > firstSlash && sp < se && se-sp >= 8 {
			x := binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(base, sp))[:])
			b := x ^ ('\\' * scanByteOnes)
			if (b-scanByteOnes)&^b&scanByteHighBits == 0 {
				// A transition may reread this word; structural parsing stays
				// in one place for both normal scanning and recovery.
				goto scanWords
			}
		}
		goto escapedOutside
	escapedEOF:
	}

	return -int(types.ERR_INVALID_CHAR)
}

func skipValueFast(src string, pos int) (ret int, start int) {
	pos = skipBlank(src, pos)
	if pos < 0 {
		return pos, -1
	}
	switch c := src[pos]; c {
	case 'n':
		ret = decodeNull(src, pos)
	case '"':
		ret, _ = skipString(src, pos)
	case '{':
		ret = skipPair(src, pos, '{', '}')
	case '[':
		ret = skipPair(src, pos, '[', ']')
	case 't':
		ret = decodeTrue(src, pos)
	case 'f':
		ret = decodeFalse(src, pos)
	case '-', '+', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		ret = skipNumber(src, pos)
	default:
		ret = -int(types.ERR_INVALID_CHAR)
	}
	return ret, pos
}

func skipValue(src string, pos int) (ret int, start int) {
	return skipValueDepth(src, pos, 0)
}

func skipValueDepth(src string, pos int, depth int) (ret int, start int) {
	if uint(pos) >= uint(len(src)) {
		return -int(types.ERR_EOF), -1
	}
	if utils.IsSpace(src[pos]) {
		pos = skipBlank(src, pos+1)
		if pos < 0 {
			return pos, -1
		}
	}
	switch c := src[pos]; c {
	case 'n':
		ret = decodeNull(src, pos)
	case '"':
		ret, _ = skipString(src, pos)
	case '{':
		ret = skipObjectDepth(src, pos, depth)
	case '[':
		ret = skipArrayDepth(src, pos, depth)
	case 't':
		ret = decodeTrue(src, pos)
	case 'f':
		ret = decodeFalse(src, pos)
	case '-', '+', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		ret = skipNumber(src, pos)
	default:
		ret = -int(types.ERR_INVALID_CHAR)
	}
	return ret, pos
}

func skipObject(src string, pos int) int {
	return skipObjectDepth(src, pos, 0)
}

// skipObjectDepth starts at the opening { already checked by skipValueDepth.
func skipObjectDepth(src string, pos int, depth int) int {
	nextDepth := depth + 1
	if nextDepth > types.MAX_RECURSE {
		return -int(types.ERR_RECURSE_EXCEED_MAX)
	}
	pos++
	if uint(pos) >= uint(len(src)) {
		return -int(types.ERR_EOF)
	}
	if utils.IsSpace(src[pos]) {
		pos = skipBlank(src, pos+1)
		if pos < 0 {
			return pos
		}
	}
	if src[pos] == '}' {
		return pos + 1
	}

	for {
		pos, _ = skipString(src, pos)
		if pos < 0 {
			return pos
		}

		pos = skipBlank(src, pos)
		if pos < 0 {
			return pos
		}
		if src[pos] != ':' {
			return -int(types.ERR_INVALID_CHAR)
		}

		pos++
		pos, _ = skipValueDepth(src, pos, nextDepth)
		if pos < 0 {
			return pos
		}

		pos = skipBlank(src, pos)
		if pos < 0 {
			return pos
		}
		if src[pos] == '}' {
			return pos + 1
		}
		if src[pos] != ',' {
			return -int(types.ERR_INVALID_CHAR)
		}

		pos++
		pos = skipBlank(src, pos)
		if pos < 0 {
			return pos
		}

	}
}

func skipArray(src string, pos int) int {
	return skipArrayDepth(src, pos, 0)
}

// skipArrayDepth starts at the opening [ already checked by skipValueDepth.
func skipArrayDepth(src string, pos int, depth int) int {
	nextDepth := depth + 1
	if nextDepth > types.MAX_RECURSE {
		return -int(types.ERR_RECURSE_EXCEED_MAX)
	}
	pos++
	if uint(pos) >= uint(len(src)) {
		return -int(types.ERR_EOF)
	}
	if utils.IsSpace(src[pos]) {
		pos = skipBlank(src, pos+1)
		if pos < 0 {
			return pos
		}
	}
	if src[pos] == ']' {
		return pos + 1
	}

	for {
		pos, _ = skipValueDepth(src, pos, nextDepth)
		if pos < 0 {
			return pos
		}

		pos = skipBlank(src, pos)
		if pos < 0 {
			return pos
		}
		if src[pos] == ']' {
			return pos + 1
		}
		if src[pos] != ',' {
			return -int(types.ERR_INVALID_CHAR)
		}
		pos++
	}
}

// DecodeString decodes a JSON string from pos and return golang string.
//   - needEsc indicates if to unescaped escaping chars
//   - hasEsc tells if the returned string has escaping chars
//   - validStr enables validating UTF8 charset
func _DecodeString(src string, pos int, needEsc bool, validStr bool) (v string, ret int, hasEsc bool) {
	p := NewParserObj(src)
	p.p = pos
	switch val := p.decodeValue(); val.Vt {
	case types.V_STRING:
		str := p.s[val.Iv : p.p-1]
		if validStr && !validate_utf8(str) {
			return "", -int(types.ERR_INVALID_UTF8), false
		}
		/* fast path: no escape sequence */
		if val.Ep == -1 {
			return str, p.p, false
		} else if !needEsc {
			return str, p.p, true
		}
		/* unquote the string */
		out, err := unquote.String(str)
		/* check for errors */
		if err != 0 {
			return "", -int(err), true
		} else {
			return out, p.p, true
		}
	default:
		return "", -int(_ERR_UNSUPPORT_TYPE), false
	}
}
