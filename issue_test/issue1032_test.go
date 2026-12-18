package issue_test

import (
	"testing"

	"github.com/bytedance/sonic/ast"
	"github.com/stretchr/testify/require"
)

func TestIssue1032(t *testing.T) {
	for name, load := range map[string]func(*ast.Node) error{
		"Load":    (*ast.Node).Load,
		"LoadAll": (*ast.Node).LoadAll,
	} {
		for _, input := range []string{`[1,]`, `{"a":1,}`} {
			t.Run(name+"/"+input, func(t *testing.T) {
				node, code := ast.NewParser(input).Parse()
				require.Zero(t, code)

				err := load(&node)
				require.Error(t, err)
				message := err.Error()
				require.Contains(t, message, "Syntax error")
				require.EqualError(t, node.Check(), message)
				require.EqualError(t, node.Load(), message)
			})
		}
	}
}
