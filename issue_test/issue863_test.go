package issue_test

import (
	"testing"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/internal/rt"
	"github.com/stretchr/testify/require"
)

func TestIssue863(t *testing.T) {
	// Copying the parent still leaves its descendants pointing into the parent.
	parent, err := sonic.GetCopyFromString(`{"data":{"nested":{"id":"abc","number":12.30}}}`, "data")
	require.NoError(t, err)
	for _, field := range []string{"id", "number"} {
		child := parent.GetByPath("nested", field)
		view, err := child.String()
		require.NoError(t, err)
		value, err := child.CopyString()
		require.NoError(t, err)
		require.Equal(t, view, value)
		require.False(t, rt.StrPtr(view) == rt.StrPtr(value))

		again, err := child.String()
		require.NoError(t, err)
		require.True(t, rt.StrPtr(view) == rt.StrPtr(again))
	}
}
