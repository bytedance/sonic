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

package kernels

import (
	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/riscv/cpu"
)

// scanString starts after the opening quote and scans a complete string in one
// kernel invocation. Strict mode checks controls and escape syntax inside that
// same scan. Both modes read only src[:size] and return relative offsets.
func scanString(src *byte, size int, validate uint64) (end, escape, errorPos int, err types.ParsingError) {
	if cpu.UseScalar {
		return scanStringScalar(src, size, validate != 0)
	}
	if validate == 0 {
		return scanStringRelaxed(src, size)
	}
	return scanStringStrict(src, size)
}

func scanStringBlock(src *byte, size int, validate uint64) (end, escape, errorPos int, err types.ParsingError, tailEvents uint64, tailWidth int) {
	if cpu.UseScalar {
		return scanStringBlockScalar(src, size, validate != 0)
	}
	if validate == 0 {
		return scanStringRelaxedBlock(src, size)
	}
	return scanStringStrictBlock(src, size)
}
