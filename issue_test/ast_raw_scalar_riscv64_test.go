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

package issue_test

import (
	"testing"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/stretchr/testify/require"
)

func TestASTRawScalarConversion(t *testing.T) {
	for name, convert := range map[string]func(*ast.Node) (any, error){
		"Interface":          (*ast.Node).Interface,
		"InterfaceUseNumber": (*ast.Node).InterfaceUseNumber,
	} {
		t.Run(name, func(t *testing.T) {
			n, err := sonic.Get([]byte(`{"value":"\u0061"}`), "value")
			require.NoError(t, err)
			require.True(t, n.IsRaw())
			value, err := convert(&n)
			require.NoError(t, err)
			require.Equal(t, "a", value)
			require.False(t, n.IsRaw())
			raw, err := n.Raw()
			require.NoError(t, err)
			require.Equal(t, `"a"`, raw)
		})
	}
}
