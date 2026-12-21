//go:build !sonic_compat && riscv64 && go1.21 && ((go1.26 && riscv64.rva22u64) || sonic_scalar)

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

package native

import (
	"math/bits"

	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/riscv/native/kernels"
)

// traversalBlock shares an immutable input block between grammar whitespace
// and successive string tokens. Token boundaries do not discard later masks.
type traversalBlock struct {
	base, end        int
	events, nonspace uint64
}

func (b *traversalBlock) load(src string, pos int, validate bool) {
	b.events, b.nonspace, b.end = kernels.TraversalMasks(src, pos, validate)
	b.base = pos
	b.end += pos
}

func (b *traversalBlock) skipString(src string, p *int, validate bool) types.ParsingError {
	pos := *p
	// Value strings reuse a block already required by grammar or a preceding key.
	// A cache miss keeps the complete scanner instead of eagerly classifying a
	// separate block whose trailing results might never be reused.
	if pos < b.end {
		events := b.events >> uint(pos-b.base)
		if events != 0 {
			pos += bits.TrailingZeros64(events)
			if src[pos] == '"' {
				*p = pos + 1
				return 0
			}
		} else {
			pos = b.end
		}
	}
	// The cached prefix has no escapes or invalid controls. Continue a long
	// string, or process the first exceptional event, in the complete scanner.
	// It retains exact escape/error semantics without re-scanning that prefix.
	var end int
	var err types.ParsingError
	if validate {
		end, err = kernels.SkipStringStrict(src[pos:])
	} else {
		end, err = kernels.SkipStringRelaxed(src[pos:])
	}
	*p = pos + end
	return err
}

func (b *traversalBlock) skipKey(src string, p *int, validate bool) types.ParsingError {
	i := *p
	if i < len(src) {
		c := src[i]
		if c == '"' {
			*p = i + 1
			return 0
		}
		if i+1 < len(src) && src[i+1] == '"' && c != '\\' && (!validate || c >= ' ') {
			*p = i + 2
			return 0
		}
	}
	// Keys populate the shared block, then consume its first event directly.
	// Keeping that work together avoids routing the same position through a
	// separate cache loader and the value-string recovery helper.
	var events uint64
	if i >= b.end {
		var width int
		events, b.nonspace, width = kernels.TraversalMasks(src, i, validate)
		b.base, b.end, b.events = i, i+width, events
	} else {
		events = b.events >> uint(i-b.base)
	}
	if events != 0 {
		i += bits.TrailingZeros64(events)
		if src[i] == '"' {
			*p = i + 1
			return 0
		}
	} else {
		i = b.end
	}
	var end int
	var err types.ParsingError
	if validate {
		end, err = kernels.SkipStringStrict(src[i:])
	} else {
		end, err = kernels.SkipStringRelaxed(src[i:])
	}
	*p = i + end
	return err
}
