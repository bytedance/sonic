package ast

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bytedance/sonic/internal/rt"
	"github.com/stretchr/testify/require"
)

func TestNodeCopyString(t *testing.T) {
	for _, tc := range []struct {
		name string
		node Node
	}{
		{"string", NewString("a string")},
		{"raw", NewRaw(`"你好"`)},
		{"escaped", NewRaw(`"a\nb"`)},
		{"number", NewNumber("1.2300e+04")},
		{"any string", NewAny("a string")},
		{"any number", NewAny(json.Number("1.2300e+04"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.node.CopyString()
			require.NoError(t, err)
			want, err := tc.node.String()
			require.NoError(t, err)
			require.Equal(t, want, got)
			require.False(t, rt.StrPtr(got) == rt.StrPtr(want), "copy shares storage with the node")
		})
	}
}

func TestNodeCopyStringConversions(t *testing.T) {
	for _, n := range []Node{
		NewBool(true), NewBool(false), NewNull(), NewString(""), NewAny(false),
		NewAny(int64(-100)), NewAny(uint32(12345)), NewAny(1.25),
		NewAny([]byte("data")), NewRaw(`[1]`), NewRaw(`{}`), NewRaw(`{`), {},
	} {
		want, err := n.String()
		got, copyErr := n.CopyString()
		require.Equal(t, err, copyErr)
		require.Equal(t, want, got)
	}
	_, err := (*Node)(nil).CopyString()
	require.ErrorIs(t, err, ErrNotExist)
}

var copyStringSink string

func BenchmarkNodeCopyString(b *testing.B) {
	for _, tc := range []struct {
		name string
		node Node
	}{
		{"text", NewString("small field")},
		{"integer", NewAny(int64(123456789))},
		{"bool", NewBool(true)},
	} {
		b.Run(tc.name+"/CopyString", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				copyStringSink, _ = tc.node.CopyString()
			}
		})
		b.Run(tc.name+"/Clone", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				value, _ := tc.node.String()
				copyStringSink = strings.Clone(value)
			}
		})
	}
}
