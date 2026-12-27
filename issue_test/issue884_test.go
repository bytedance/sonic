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

type issue884Struct struct {
	F   float32   `json:"f"`
	S   float32   `json:"s,string"`
	P   *float32  `json:"p"`
	Arr []float32 `json:"arr"`
}

func TestIssue884Float32RoundOnce(t *testing.T) {
	// float64(x) of each input is exactly halfway between two float32 values,
	// so float32(float64(x)) rounds twice and can differ from parsing x directly.
	inputs := []string{
		"7.328900098800659",
		"-7.328900098800659",
		"1.0000000596046448",
		"1.0000000596046447753906250000000001",
		"16777217.000000001",
		"7.006492321624086e-46",
		// values that already decoded correctly
		"16777217",
		"7.006492321624085e-46",
		"1.401298464324817e-45",
		"1e-50",
		"0",
		"1",
		"0.1",
	}
	for _, in := range inputs {
		t.Run(in, func(t *testing.T) {
			var want, got float32
			jerr := json.Unmarshal([]byte(in), &want)
			serr := sonic.Unmarshal([]byte(in), &got)
			if jerr != nil {
				require.Error(t, serr)
				return
			}
			require.NoError(t, serr)
			require.Equal(t, math.Float32bits(want), math.Float32bits(got), "want %v, got %v", want, got)

			doc := `{"f":` + in + `,"s":"` + in + `","p":` + in + `,"arr":[` + in + `,` + in + `]}`
			var ws, gs issue884Struct
			require.NoError(t, json.Unmarshal([]byte(doc), &ws))
			require.NoError(t, sonic.Unmarshal([]byte(doc), &gs))
			require.Equal(t, ws, gs)

			// encoding/json does not support float map keys, so compare with the plain value.
			var m map[float32]int
			require.NoError(t, sonic.Unmarshal([]byte(`{"`+in+`":1}`), &m))
			require.Equal(t, map[float32]int{want: 1}, m)
		})
	}
}
