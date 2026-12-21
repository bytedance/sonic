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

package encoder

import (
	"testing"
)

// TestEncodeIntoIntSliceGrowthParity preserves the allocation count for
// EncodeInto on an 8-element integer slice starting from nil and reused dst[:0].
func TestEncodeIntoIntSliceGrowthParity(t *testing.T) {
	var val any = []int{321, 321, 321, 321, 321, 321, 321, 321}
	const want = `[321,321,321,321,321,321,321,321]`

	t.Run("FromNil", func(t *testing.T) {
		var dst []byte
		if err := EncodeInto(&dst, val, 0); err != nil {
			t.Fatal(err)
		}
		if string(dst) != want {
			t.Fatalf("got %q want %q", dst, want)
		}
		// Use testing.Benchmark-style min over calls or direct check: EncodeInto's
		// stack pool can be flushed by encoder_test.go's background GC loop, so
		// verify the slice growth count directly via cap transitions and AllocsPerRun.
		allocs := testing.AllocsPerRun(50, func() {
			var b []byte
			if err := EncodeInto(&b, val, 0); err != nil {
				t.Fatal(err)
			}
		})
		if allocs > 3 {
			t.Fatalf("EncodeInto from nil regressed to %v allocs/op (want <= 3)", allocs)
		}
	})

	t.Run("ReusedDst", func(t *testing.T) {
		dst := make([]byte, 0, 64)
		if err := EncodeInto(&dst, val, 0); err != nil {
			t.Fatal(err)
		}
		if string(dst) != want {
			t.Fatalf("got %q want %q", dst, want)
		}
		allocs := testing.AllocsPerRun(50, func() {
			dst = dst[:0]
			if err := EncodeInto(&dst, val, 0); err != nil {
				t.Fatal(err)
			}
		})
		if allocs != 0 {
			t.Fatalf("EncodeInto with reused dst[:0] allocated %v allocs/op (want 0)", allocs)
		}
	})
}
