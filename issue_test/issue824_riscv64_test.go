//go:build riscv64 && go1.21

/**
 * Copyright 2025 ByteDance Inc.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     https://www.apache.org/licenses/LICENSE-2.0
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
	"testing"

	"github.com/bytedance/sonic"
	"github.com/stretchr/testify/require"
)

func TestFloatMap(t *testing.T) {
	js, err := sonic.ConfigStd.Marshal(map[float64]string{1: ""})

	if stdUsesJSONV2 && sonic.APIKind == sonic.UseSonicJSON {
		require.Error(t, err)
		return
	}

	js0, err0 := json.Marshal(map[float64]string{1: ""})
	require.Equal(t, err0 == nil, err == nil)
	require.Equal(t, string(js0), string(js))
}
