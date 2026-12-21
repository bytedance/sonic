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
	"github.com/bytedance/sonic/internal/riscv/rt"
)

// ScanNumber scans one JSON number prefix without skipping space or converting
// its value. The caller validates the following delimiter: "01" ends after "0"
// and "1+2" ends before '+'. Once a fraction or exponent begins, its digits are
// mandatory. On error, end is the offending byte, or len(src) for ERR_EOF.
// An out-of-range start returns ERR_INVALID_CHAR and the unchanged start.
// No readable padding is needed.
func ScanNumber(src string, start int) (end int, err types.ParsingError) {
	if start < 0 || start > len(src) {
		return start, types.ERR_INVALID_CHAR
	}
	tail := src[start:]
	if cpu.UseScalar {
		end, err = numberScanScalar(rt.StringData(tail), len(tail), 0)
		return start + end, err
	}
	end, err = numberScan(rt.StringData(tail), len(tail), 0)
	return start + end, err
}

// ScanNumberStrict scans the native skip-number candidate grammar. It rejects
// repeated decimal points, exponents, and signs, and misplaced markers within
// the candidate. A leading zero still ends the prefix unless followed by '.'
// or an exponent. Unlike ScanNumber, "1e+" reports ERR_INVALID_CHAR at '+'.
// Error offsets, start bounds, and readable input requirements match ScanNumber.
func ScanNumberStrict(src string, start int) (end int, err types.ParsingError) {
	if start < 0 || start > len(src) {
		return start, types.ERR_INVALID_CHAR
	}
	tail := src[start:]
	if cpu.UseScalar {
		end, err = numberScanScalar(rt.StringData(tail), len(tail), 1)
		return start + end, err
	}
	end, err = numberScan(rt.StringData(tail), len(tail), 1)
	return start + end, err
}

// SkipNumber returns the first '}', ']', ',', or JSON whitespace byte at or
// after start, or len(src). It deliberately does not validate number syntax.
// start must be in [0, len(src)]. No readable padding is needed.
func SkipNumber(src string, start int) (end int) {
	tail := src[start:]
	if cpu.UseScalar {
		end, _ = numberScanScalar(rt.StringData(tail), len(tail), 2)
		return start + end
	}
	end, _ = numberScan(rt.StringData(tail), len(tail), 2)
	return start + end
}
