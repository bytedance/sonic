//go:build !sonic_compat && linux && riscv64 && go1.21 && ((go1.26 && riscv64.rva22u64) || sonic_scalar)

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
	"strings"
	"testing"

	"github.com/bytedance/sonic/internal/riscv/rt"
)

func TestStringDecodeShortSpansGuardPages(t *testing.T) {
	_, inputPage := stringDecodePages(t)
	_, outputPage := stringDecodePages(t)
	const plain = "0123456789abcdef"
	for gap := 0; gap <= len(plain); gap++ {
		for contraction := 1; contraction <= 9; contraction++ {
			// Short plain spans between escapes exercise overlapping copies.
			body := strings.Repeat(`\n`, contraction) + plain[:gap] + `\t`
			want := stringDecodeOracle(t, body)
			input := inputPage[len(inputPage)-len(body):]
			output := outputPage[len(outputPage)-len(body):]
			copy(input, body)
			for i := range output {
				output[i] = 0xa5
			}
			written, pos, code := UnquoteBuffer(rt.SliceData(input), len(input), rt.SliceData(output), 0)
			if written != len(want) || pos != -1 || code != 0 || string(output[:written]) != want {
				t.Fatalf("guarded short span gap=%d contraction=%d: written=%d pos=%d code=%d",
					gap, contraction, written, pos, code)
			}
			for _, c := range output[written:] {
				if c != 0xa5 {
					t.Fatalf("guarded short span wrote beyond output: gap=%d contraction=%d", gap, contraction)
				}
			}
			written, pos, code = UnquoteBuffer(rt.SliceData(input), len(input), rt.SliceData(input), 0)
			if written != len(want) || pos != -1 || code != 0 || string(input[:written]) != want ||
				string(input[written:]) != body[written:] {
				t.Fatalf("guarded in-place short span gap=%d contraction=%d: written=%d pos=%d code=%d",
					gap, contraction, written, pos, code)
			}
		}
	}
}
