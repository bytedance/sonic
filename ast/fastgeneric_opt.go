//go:build (amd64 && go1.17 && !go1.27) || (arm64 && go1.20 && !go1.27)
// +build amd64,go1.17,!go1.27 arm64,go1.20,!go1.27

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

package ast

import (
	optdec "github.com/bytedance/sonic/internal/decoder/optdec"
	"github.com/bytedance/sonic/internal/native/types"
)

// fastGeneric builds both outputs from one native parse. Concurrent nodes
// retain the standard parser's locking and lazy child publication rules.
func (self *Node) fastGeneric(useNumber bool) (interface{}, bool) {
	if self == nil || self.m != nil {
		return nil, false
	}
	t := self.loadt()
	if t != types.V_OBJECT|_V_RAW && t != types.V_ARRAY|_V_RAW {
		return nil, false
	}
	var parsed Node
	var value interface{}
	if !optdec.WithGenericDOM(self.toString(), func(root optdec.Node, ctx *optdec.Context) bool {
		var ok bool
		parsed, value, ok = genericDOMValue(root, ctx, useNumber)
		return ok
	}) {
		return nil, false
	}
	*self = parsed
	return value, true
}

// genericDOMValue preserves the order and original number text in the AST,
// while converting each value before assigning duplicate keys in the result.
func genericDOMValue(n optdec.Node, ctx *optdec.Context, useNumber bool) (Node, interface{}, bool) {
	switch n.Type() {
	case optdec.KObject:
		obj := n.Object()
		size := obj.Len()
		out := make(map[string]interface{}, size)
		if size == 0 {
			return Node{t: types.V_OBJECT}, out, true
		}
		pairs := new(linkedPairs)
		child := optdec.NewNode(obj.Children())
		for i := 0; i < size; i++ {
			key, ok := child.AsStr(ctx)
			if !ok {
				return Node{}, nil, false
			}
			child = optdec.NewNode(child.Next())
			v, generic, ok := genericDOMValue(child, ctx, useNumber)
			if !ok {
				return Node{}, nil, false
			}
			pairs.Push(NewPair(key, v))
			out[key] = generic
			child = optdec.NewNode(child.Next())
		}
		return newObject(pairs), out, true
	case optdec.KArray:
		arr := n.Array()
		size := arr.Len()
		out := make([]interface{}, size)
		if size == 0 {
			return Node{t: types.V_ARRAY}, out, true
		}
		nodes := new(linkedNodes)
		child := optdec.NewNode(arr.Children())
		for i := range out {
			v, generic, ok := genericDOMValue(child, ctx, useNumber)
			if !ok {
				return Node{}, nil, false
			}
			nodes.Push(v)
			out[i] = generic
			child = optdec.NewNode(child.Next())
		}
		return newArray(nodes), out, true
	case optdec.KNull:
		return NewNull(), nil, true
	case optdec.KTrue, optdec.KFalse:
		b := n.Bool()
		return NewBool(b), b, true
	case optdec.KStringCommon, optdec.KStringEscaped:
		text, ok := n.AsStr(ctx)
		if !ok {
			return Node{}, nil, false
		}
		return NewString(text), text, true
	case optdec.KRawNumber:
		num := n.Number(ctx)
		if useNumber {
			return NewNumber(string(num)), num, true
		}
		f, err := num.Float64()
		if err != nil {
			return Node{}, nil, false
		}
		return NewNumber(string(num)), f, true
	default:
		return Node{}, nil, false
	}
}
