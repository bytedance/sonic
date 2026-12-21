//go:build riscv64 && go1.21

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

package number

import (
	"github.com/bytedance/sonic/internal/native/types"
)

// Kind identifies a parsed number's representation.
type Kind uint8

const (
	Invalid Kind = iota
	Signed
	Unsigned
	Float
)

// Result contains a parsed JSON number. Only the field selected by Kind is
// meaningful. Nonnegative integer tokens use Unsigned, negative integer tokens
// use Signed, and decimals, exponents, and integers outside those ranges use
// Float. The token "-0" is Signed zero; "-0.0" retains its floating-point sign.
type Result struct {
	Kind    Kind
	Int64   int64
	Uint64  uint64
	Float64 float64
}

// ParsePrefix validates and converts one JSON number beginning at start. Its
// end position and syntax errors follow Scan; the caller checks the following
// delimiter. Floating-point overflow returns the consumed end position, a
// Float result containing signed infinity, and ERR_FLOAT_INFINITY.
//
// Integer syntax and accumulation share a single bounded pass. Common decimal
// suffixes continue that pass and use one correctly rounded multiplication or
// division. Other fractions, exponents, and integers beyond uint64 use the
// existing scanner and strconv's correctly rounded float conversion.
func ParsePrefix(s string, start int) (Result, int, types.ParsingError) {
	if start < 0 || start > len(s) {
		return Result{}, start, types.ERR_INVALID_CHAR
	}
	i := start
	if i == len(s) {
		return Result{}, i, types.ERR_EOF
	}
	negative := s[i] == '-'
	if negative {
		i++
		if i == len(s) {
			return Result{}, i, types.ERR_EOF
		}
	}
	digit := s[i] - '0'
	if digit > 9 {
		return Result{}, i, types.ERR_INVALID_CHAR
	}
	value := uint64(digit)
	i++
	if digit != 0 {
		// Every sequence of at most 19 decimal digits fits in uint64. Keep
		// overflow checks out of this bounded accumulation window; only a
		// twentieth digit can cross the unsigned limit.
		limit := len(s)
		if len(s)-i > 18 {
			limit = i + 18
		}
		for i < limit {
			digit = s[i] - '0'
			if digit > 9 {
				goto integerEnd
			}
			value = value*10 + uint64(digit)
			i++
		}
		for i < len(s) {
			digit = s[i] - '0'
			if digit > 9 {
				break
			}
			// Guard before multiplication, including MaxUint64's final digit.
			const cutoff = ^uint64(0) / 10
			if value > cutoff || value == cutoff && digit > 5 {
				return parseFloatPrefix(s, start)
			}
			value = value*10 + uint64(digit)
			i++
		}
	}
integerEnd:
	if i < len(s) && (s[i] == '.' || s[i]|0x20 == 'e') {
		return parseFloatSuffix(s, start, i, value, negative)
	}
	if negative {
		if value <= 1<<63 {
			return Result{Kind: Signed, Int64: -int64(value)}, i, 0
		}
		result, err := parseFloat(s[start:i])
		return result, i, err
	}
	return Result{Kind: Unsigned, Uint64: value}, i, 0
}

// ParseValidatedNumber converts an already lexically-validated JSON number span
// without re-deciding the token boundary. The entire span [0, len(span))
// must constitute one valid JSON number token; non-JSON forms (empty, leading '+',
// leading-zero integers like "01", hex, underscores, NaN/Inf, or trailing bytes)
// are rejected rather than truncated to a shorter prefix.
func ParseValidatedNumber(span string) (Result, types.ParsingError) {
	if len(span) == 0 {
		return Result{}, types.ERR_EOF
	}
	i := 0
	negative := span[0] == '-'
	if negative {
		i++
		if i == len(span) {
			return Result{}, types.ERR_EOF
		}
	}
	digit := span[i] - '0'
	if digit > 9 {
		return Result{}, types.ERR_INVALID_CHAR
	}
	value := uint64(digit)
	i++
	if digit != 0 {
		limit := len(span)
		if len(span)-i > 18 {
			limit = i + 18
		}
		for i < limit {
			digit = span[i] - '0'
			if digit > 9 {
				goto spanIntEnd
			}
			value = value*10 + uint64(digit)
			i++
		}
		for i < len(span) {
			digit = span[i] - '0'
			if digit > 9 {
				break
			}
			const cutoff = ^uint64(0) / 10
			if value > cutoff || (value == cutoff && digit > 5) {
				return parseValidatedFloatSpan(span)
			}
			value = value*10 + uint64(digit)
			i++
		}
	}
spanIntEnd:
	if i == len(span) {
		if negative {
			if value <= 1<<63 {
				return Result{Kind: Signed, Int64: -int64(value)}, 0
			}
			return parseFloat(span)
		}
		return Result{Kind: Unsigned, Uint64: value}, 0
	}
	if span[i] == '.' || span[i]|0x20 == 'e' {
		v, end, ok := exactFloatSuffix(span, i, value, negative)
		if end == len(span) {
			if ok {
				return Result{Kind: Float, Float64: v}, 0
			}
			return parseFloat(span)
		}
		if end != 0 {
			return Result{}, types.ERR_INVALID_CHAR
		}
		return parseValidatedFloatSpan(span)
	}
	return Result{}, types.ERR_INVALID_CHAR
}

func parseValidatedFloatSpan(span string) (Result, types.ParsingError) {
	end, err := scanGeneric(span, 0)
	if err != 0 {
		return Result{}, err
	}
	if end != len(span) {
		return Result{}, types.ERR_INVALID_CHAR
	}
	return parseFloat(span)
}

// Keep both suffix outcomes behind one call so integer-only parsing does not
// retain the original token arguments across a speculative conversion call.
func parseFloatSuffix(s string, start, suffix int, mantissa uint64, negative bool) (Result, int, types.ParsingError) {
	v, end, ok := exactFloatSuffix(s, suffix, mantissa, negative)
	if ok {
		return Result{Kind: Float, Float64: v}, end, 0
	}
	if end != 0 {
		// The exact path already validated the entire token; only conversion
		// needs the general implementation.
		result, err := parseFloat(s[start:end])
		return result, end, err
	}
	return parseFloatPrefix(s, start)
}

func parseFloatPrefix(s string, start int) (Result, int, types.ParsingError) {
	end, err := Scan(s, start)
	if err != 0 {
		return Result{}, end, err
	}
	result, err := parseFloat(s[start:end])
	return result, end, err
}

func parseFloat(s string) (Result, types.ParsingError) {
	v, ok := ParseValidJSONFloat64(s)
	result := Result{Kind: Float, Float64: v}
	if !ok {
		// The caller has already validated JSON number syntax, so only a
		// range error is possible here.
		return result, types.ERR_FLOAT_INFINITY
	}
	return result, 0
}
