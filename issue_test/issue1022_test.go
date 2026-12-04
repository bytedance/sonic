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

package issue_test

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/stretchr/testify/require"
)

type issue1022Struct struct {
	F64 float64
	F32 float32
	Any interface{}
}

func TestIssue1022_NegativeZeroInteger(t *testing.T) {
	inputs := []string{`-0`, `[-0]`, `[1,-0]`, `{"a":-0}`, `-0.0`, `[-0e0]`}
	for _, cfg := range []sonic.API{sonic.ConfigDefault, sonic.ConfigStd} {
		for _, in := range inputs {
			var got, exp interface{}
			require.NoError(t, cfg.UnmarshalFromString(in, &got), in)
			require.NoError(t, json.Unmarshal([]byte(in), &exp), in)
			require.Equal(t, exp, got, in)
			requireSameFloatBits(t, exp, got, in)
		}

		var f64 float64
		require.NoError(t, cfg.UnmarshalFromString(`-0`, &f64))
		require.True(t, math.Signbit(f64))

		var f32 float32
		require.NoError(t, cfg.UnmarshalFromString(`-0`, &f32))
		require.True(t, math.Signbit(float64(f32)))

		var fs []float64
		require.NoError(t, cfg.UnmarshalFromString(`[-0,0]`, &fs))
		require.True(t, math.Signbit(fs[0]))
		require.False(t, math.Signbit(fs[1]))

		var st issue1022Struct
		require.NoError(t, cfg.UnmarshalFromString(`{"F64":-0,"F32":-0,"Any":-0}`, &st))
		require.True(t, math.Signbit(st.F64))
		require.True(t, math.Signbit(float64(st.F32)))
		require.True(t, math.Signbit(st.Any.(float64)))
	}
}

func requireSameFloatBits(t *testing.T, exp, got interface{}, in string) {
	switch e := exp.(type) {
	case float64:
		require.Equal(t, math.Float64bits(e), math.Float64bits(got.(float64)), in)
	case []interface{}:
		g := got.([]interface{})
		for i := range e {
			requireSameFloatBits(t, e[i], g[i], in)
		}
	case map[string]interface{}:
		g := got.(map[string]interface{})
		for k := range e {
			requireSameFloatBits(t, e[k], g[k], in)
		}
	}
}
