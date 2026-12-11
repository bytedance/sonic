/*
 * Copyright 2021 ByteDance Inc.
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

package optdec

import (
	"encoding/json"

	"github.com/bytedance/sonic/internal/decoder/consts"
	"github.com/bytedance/sonic/internal/rt"
)

// DecodeGeneric decodes one json value from s into a generic
// interface{}/[]interface{}/map[string]interface{} value. It backs the ast
// package's raw-node Interface() fast path; ok=false on any error lets the
// caller fall back to its canonical (error-exact) path.
func DecodeGeneric(s string, useNumber bool) (interface{}, bool) {
	var v interface{}
	ok := WithGenericDOM(s, func(root Node, ctx *Context) bool {
		// Validate every number before the result map can overwrite duplicate keys.
		if !useNumber {
			end := root.Next()
			it := NewNodeIter(root)
			for it.Peek().cptr != end {
				n := it.Next()
				if n.IsRawNumber() {
					if _, err := n.Number(ctx).Float64(); err != nil {
						return false
					}
				}
			}
		}
		var err error
		v, err = root.AsEface(ctx)
		return err == nil
	})
	if !ok {
		return nil, false
	}
	// without OptionUseNumber the caller's contract is that all numbers are
	// float64; normalize the whole tree back to float64 and bail out on
	// values that cannot be represented, letting the caller fall back.
	if !useNumber {
		var ok bool
		if v, ok = numbersToFloat64(v); !ok {
			return nil, false
		}
	}
	return v, true
}

// WithGenericDOM visits a complete JSON value using the number-preserving
// native parser. The DOM and borrowed parser storage are valid only during visit.
func WithGenericDOM(s string, visit func(Node, *Context) bool) bool {
	ctx, err := NewContext(s, 0, uint64(consts.OptionUseNumber), rt.AnyType)
	defer ctx.Delete()
	if err != nil {
		return false
	}
	for pos := ctx.Parser.Pos(); pos < len(s); pos++ {
		switch s[pos] {
		case ' ', '\t', '\n', '\r':
		default:
			return false
		}
	}
	return visit(ctx.Root(), &ctx)
}

// numbersToFloat64 converts every json.Number inside a decoded generic tree
// to float64 in place, reporting false if any conversion fails.
func numbersToFloat64(v interface{}) (interface{}, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return nil, false
		}
		return f, true
	case map[string]interface{}:
		for k, e := range x {
			n, ok := numbersToFloat64(e)
			if !ok {
				return nil, false
			}
			x[k] = n
		}
		return x, true
	case []interface{}:
		for i := range x {
			n, ok := numbersToFloat64(x[i])
			if !ok {
				return nil, false
			}
			x[i] = n
		}
		return x, true
	default:
		return v, true
	}
}
