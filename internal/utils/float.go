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

package utils

import (
	"math"
	"strconv"
)

// IsFloat32Halfway reports whether f lies exactly halfway between two adjacent
// float32 values. Only then can float32(f) differ from rounding the original
// decimal number to float32 directly (double rounding).
func IsFloat32Halfway(f float64) bool {
	b := math.Float64bits(f)
	e := int(b>>52) & 0x7ff
	if e == 0 || e == 0x7ff {
		// zero, float64 subnormals (far below the float32 range), Inf or NaN
		return false
	}
	m := b&(1<<52-1) | 1<<52
	// number of float64 mantissa bits below the float32 precision at this exponent:
	// 29 for normal float32 values, more for float32 subnormals (exponent < -126).
	n := 29
	if e < 1023-126 {
		n = 1023 - 126 + 29 - e
	}
	if n > 53 {
		return false
	}
	return m&(1<<n-1) == 1<<(n-1)
}

// Float32 converts f, the float64 nearest to the JSON number s, to float32.
// When f is halfway between two float32 values, s is parsed again as float32,
// so the result is rounded only once, like encoding/json does.
func Float32(s string, f float64) float32 {
	if IsFloat32Halfway(f) {
		if v, err := strconv.ParseFloat(s, 32); err == nil {
			return float32(v)
		}
	}
	return float32(f)
}
