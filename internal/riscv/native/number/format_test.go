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

package number_test

import (
	"encoding/json"
	"math"
	"math/rand"
	"testing"

	"github.com/bytedance/sonic/internal/riscv/native/number"
)

func TestAppendFloat(t *testing.T) {
	tests := []struct {
		v    float64
		bits int
		want string
	}{
		{0, 64, "0"}, {math.Copysign(0, -1), 64, "-0"},
		{1e-6, 64, "0.000001"}, {1e-7, 64, "1e-7"},
		{1e20, 64, "100000000000000000000"}, {1e21, 64, "1e+21"},
		{-1e-7, 64, "-1e-7"}, {-1e21, 64, "-1e+21"},
		{math.SmallestNonzeroFloat64, 64, "5e-324"},
		{math.MaxFloat64, 64, "1.7976931348623157e+308"},
		{1234e-320, 64, "1.234e-317"},
		{12.34, 64, "12.34"},
		{0, 32, "0"}, {math.Copysign(0, -1), 32, "-0"},
		{1e-6, 32, "0.000001"}, {1e-7, 32, "1e-7"},
		{1e20, 32, "100000000000000000000"}, {1e21, 32, "1e+21"},
		{math.SmallestNonzeroFloat32, 32, "1e-45"},
		{math.MaxFloat32, 32, "3.4028235e+38"},
		{16777217, 32, "16777216"}, {0.1, 32, "0.1"},
	}
	for _, tt := range tests {
		for _, capacity := range []int{0, 128} {
			dst := append(make([]byte, 0, capacity), "prefix:"...)
			got := string(number.AppendFloat(dst, tt.v, tt.bits))
			if got != "prefix:"+tt.want {
				t.Errorf("AppendFloat(%g, %d), cap=%d = %q, want %q", tt.v, tt.bits, capacity, got, "prefix:"+tt.want)
			}
		}
	}
}

func TestAppendFloatNonFinite(t *testing.T) {
	for _, bits := range []int{32, 64} {
		for _, v := range []float64{math.Inf(1), math.Inf(-1), math.NaN()} {
			dst := []byte("unchanged")
			got := number.AppendFloat(dst, v, bits)
			if string(got) != "unchanged" || &got[0] != &dst[0] {
				t.Errorf("AppendFloat(%g, %d) modified dst: %q", v, bits, got)
			}
		}
	}
	if got := string(number.AppendFloat([]byte("prefix"), math.MaxFloat64, 32)); got != "prefix" {
		t.Errorf("float32 overflow appended %q", got)
	}
}

func TestAppendFloatInvalidBits(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("AppendFloat with invalid bits did not panic")
		}
	}()
	number.AppendFloat(nil, 1, 16)
}

func TestAppendFloatAgainstCompatibility(t *testing.T) {
	for _, boundary := range []float64{1e-6, 1e21} {
		for _, v := range []float64{math.Nextafter(boundary, 0), boundary, math.Nextafter(boundary, math.Inf(1))} {
			compareFloatWithJSON(t, v, 64)
			compareFloatWithJSON(t, -v, 64)
		}
		b32 := float32(boundary)
		for _, v := range []float32{math.Nextafter32(b32, 0), b32, math.Nextafter32(b32, float32(math.Inf(1)))} {
			compareFloatWithJSON(t, float64(v), 32)
			compareFloatWithJSON(t, -float64(v), 32)
		}
	}
	// Match the current native formatter's existing random comparison against
	// encoding/json, also the current compatibility backend, with a fixed seed.
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 10000; i++ {
		compareFloatWithJSON(t, math.Float64frombits(rng.Uint64()), 64)
		compareFloatWithJSON(t, float64(math.Float32frombits(rng.Uint32())), 32)
	}
}

func TestAppendFloatIntegerBoundaries(t *testing.T) {
	for i := -512; i <= 512; i++ {
		compareFloatWithJSON(t, float64(i), 64)
		compareFloatWithJSON(t, float64(i), 32)
	}
	// Fractions next to integers must retain shortest-float formatting.
	// Beyond each precision's exact-integer range, even an integral float can
	// have a shorter rounded decimal, for example float64(1<<60).
	for _, v := range []float64{1, 2, 1e6, 1<<24 - 1, 1 << 24, 1<<53 - 1, 1 << 53, 1 << 60, 1e20, 1e21} {
		for _, neighbor := range []float64{math.Nextafter(v, 0), v, math.Nextafter(v, math.Inf(1))} {
			compareFloatWithJSON(t, neighbor, 64)
			compareFloatWithJSON(t, -neighbor, 64)
		}
		v32 := float32(v)
		for _, neighbor := range []float32{math.Nextafter32(v32, 0), v32, math.Nextafter32(v32, float32(math.Inf(1)))} {
			compareFloatWithJSON(t, float64(neighbor), 32)
			compareFloatWithJSON(t, -float64(neighbor), 32)
		}
	}
	rng := rand.New(rand.NewSource(2))
	for i := 0; i < 10000; i++ {
		integer64 := int64(rng.Uint64()>>10) - 1<<53
		integer32 := int64(rng.Uint32()>>7) - 1<<24
		compareFloatWithJSON(t, float64(integer64), 64)
		compareFloatWithJSON(t, float64(integer32), 32)
	}
}

func compareFloatWithJSON(t *testing.T, v float64, bits int) {
	t.Helper()
	var value interface{} = v
	if bits == 32 {
		value = float32(v)
	}
	want, err := json.Marshal(value)
	got := number.AppendFloat(nil, v, bits)
	if err != nil {
		if len(got) != 0 {
			t.Errorf("non-finite %g (%d bits) formatted as %q", v, bits, got)
		}
	} else if string(got) != string(want) {
		t.Errorf("AppendFloat(%g, %d) = %q, want %q", v, bits, got, want)
	}
}
