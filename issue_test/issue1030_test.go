package issue_test

import (
	"testing"

	"github.com/bytedance/sonic/ast"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIssue1030NegativeIndexAfterUnset(t *testing.T) {
	for _, input := range []string{`[1,2,3]`, `{"a":1,"b":2,"c":3}`} {
		t.Run(input, func(t *testing.T) {
			root := ast.NewRaw(input)
			ok, err := root.UnsetByIndex(1)
			require.NoError(t, err)
			require.True(t, ok)
			first := root.Index(0)
			require.True(t, first.Exists())

			assert.False(t, root.Index(-1).Exists())
			assert.Nil(t, root.IndexPair(-1))
			ok, err = root.UnsetByIndex(-1)
			assert.ErrorIs(t, err, ast.ErrNotExist)
			assert.False(t, ok)
			assert.Same(t, first, root.Index(0))
		})
	}
}
