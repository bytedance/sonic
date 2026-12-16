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
	"github.com/bytedance/sonic/internal/decoder/consts"
	"github.com/bytedance/sonic/internal/rt"
)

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
