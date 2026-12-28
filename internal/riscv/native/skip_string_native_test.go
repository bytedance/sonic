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
	"strings"
	"testing"

	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/riscv/native/kernels"
)

func TestRISCVSkipStringEvents(t *testing.T) {
	for _, prefix := range []int{0, 1, 7, 8, 15, 16, 31, 63, 64, 65} {
		for value := 0; value < 256; value++ {
			for _, suffix := range []string{"", `"`, `" ,0]`, `\\"tail"`} {
				src := `xxx"` + strings.Repeat("a", prefix) + string([]byte{byte(value)}) + suffix
				for _, flags := range []uint64{0, types.F_VALIDATE_STRING, types.F_VALIDATE_STRING | noValidateJSON} {
					validate := flags&types.F_VALIDATE_STRING != 0 && flags&noValidateJSON == 0
					wantEnd, _, _, wantErr := kernels.ScanString(src, 3, validate)
					pos := 4
					if err := skipStringToken(src, &pos, flags); pos != wantEnd || err != wantErr {
						t.Fatalf("prefix=%d byte=%#x suffix=%q flags=%d: got (%d,%v), want (%d,%v)", prefix, value, suffix, flags, pos, err, wantEnd, wantErr)
					}
				}
			}
		}
	}
}
