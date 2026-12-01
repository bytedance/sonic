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
	"github.com/bytedance/sonic/internal/rt"
)

// fastGeneric decodes the raw json text of a container node directly into a
// generic value via the optdec fast path, bypassing the intermediate Node
// tree (which Interface() discards anyway). ok=false when the node is not a
// raw container or the text fails to decode, letting the caller fall back to
// its canonical (error-exact) path.
//
// Observable side effect (declared in Interface()'s doc comment): the node is
// NOT re-parsed, so it stays raw afterwards — IsRaw() remains true and Raw()
// keeps returning the original, whitespace-preserving text rather than the
// normalized compacted form of the canonical path.
//
// This file carries the same build constraint as api.go: it may only pull in
// optdec (which depends on internal/native) on the platforms where the native
// implementation exists, so tagless files in this package never break the
// compat builds.
func (self *Node) fastGeneric(useNumber bool) (interface{}, bool) {
	if self == nil {
		return nil, false
	}
	// ConcurrentRead raw nodes (m != nil) may be lazily parsed by a concurrent
	// reader: parseRaw's assign() rewrites self.p/self.l under the write lock.
	// Reading p/l here must therefore follow the same rlock/runlock convention
	// as Raw()/Interface()'s other paths, or this read races with that write
	// (and a torn p/l pair can build an out-of-bounds string). Plain nodes
	// (m == nil) take no lock at all; the nil check is free.
	if lock := self.rlock(); lock {
		defer self.runlock()
	}
	t := self.loadt()
	if t&_V_RAW == 0 {
		return nil, false
	}
	if base := t & _MASK_RAW; base != types.V_OBJECT && base != types.V_ARRAY {
		return nil, false
	}
	if v, ok := optdec.DecodeGeneric(rt.StrFrom(self.p, int64(self.l)), useNumber); ok {
		return v, true
	}
	return nil, false
}
