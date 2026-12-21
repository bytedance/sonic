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

package alg

import (
	"math"

	"github.com/bytedance/sonic/internal/riscv/native/number"
)

// The Go formatter already appends to a Go slice. Keep that slice through
// the caller instead of reserving a native output region and rebuilding it.
func F64toa(buf []byte, v float64) []byte {
	if math.Float64bits(v) == 0 {
		return append(buf, '0')
	}
	return number.AppendFloat64(buf, v)
}

func F32toa(buf []byte, v float32) []byte {
	if math.Float32bits(v) == 0 {
		return append(buf, '0')
	}
	return number.AppendFloat32(buf, v)
}
