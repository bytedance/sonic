//go:build riscv64 && go1.21 && (sonic_compat || (!(go1.26 && riscv64.rva22u64) && !sonic_scalar))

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

package sonic

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/bytedance/sonic/decoder"
	"github.com/stretchr/testify/require"
)

func assertDecoderTrailingSyntaxError(t *testing.T, err error, fullSrc string, wantZeroBasedPos int) {
	t.Helper()
	require.Error(t, err)
	var se decoder.SyntaxError
	require.True(t, errors.As(err, &se), "expected decoder.SyntaxError, got %T: %v", err, err)
	require.NotEmpty(t, se.Error())
	require.NotEmpty(t, se.Description())

	// Reconstruct single-value reference at the same offset to compare stdlib Offset convention.
	ref := make([]byte, wantZeroBasedPos+len(fullSrc[wantZeroBasedPos:]))
	for i := 0; i < wantZeroBasedPos; i++ {
		ref[i] = ' '
	}
	if wantZeroBasedPos > 0 {
		ref[0] = '0'
	}
	copy(ref[wantZeroBasedPos:], fullSrc[wantZeroBasedPos:])
	var sink interface{}
	stdErr := json.Unmarshal(ref, &sink)
	var stdSE *json.SyntaxError
	require.ErrorAs(t, stdErr, &stdSE)
	require.Equal(t, stdSE.Offset, se.Offset)
}
