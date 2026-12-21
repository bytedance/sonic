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

package ast

import (
	"encoding/json"
	"errors"
	"math"
	"sync"

	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/riscv/jsonscan"
	"github.com/bytedance/sonic/internal/riscv/native/number"
	"github.com/bytedance/sonic/internal/riscv/rt"
	"github.com/bytedance/sonic/unquote"
)

const maxPooledASTUnescCap = 4096

var (
	errASTVisitorNumFault = errors.New("ast: number conversion fault")

	astScanMachinePool = sync.Pool{
		New: func() interface{} {
			return &jsonscan.Machine{}
		},
	}
)

func acquireASTScanMachine() *jsonscan.Machine {
	return astScanMachinePool.Get().(*jsonscan.Machine)
}

func releaseASTScanMachine(m *jsonscan.Machine) {
	unesc := m.Unesc
	m.ReleasePoolRefs()
	if cap(unesc) <= maxPooledASTUnescCap {
		m.Unesc = unesc[:0]
	}
	astScanMachinePool.Put(m)
}

func mapScanErrorToAST(code jsonscan.ScanError) types.ParsingError {
	switch code {
	case jsonscan.ErrEOF:
		return types.ERR_EOF
	case jsonscan.ErrInvalidEscape:
		return types.ERR_INVALID_ESCAPE
	case jsonscan.ErrFloatInf:
		return types.ERR_FLOAT_INFINITY
	case jsonscan.ErrDepthOverflow, jsonscan.ErrSpanOverflow:
		return types.ERR_RECURSE_EXCEED_MAX
	default:
		return types.ERR_INVALID_CHAR
	}
}

type eagerFrameKind uint8

const (
	eagerFrameObject eagerFrameKind = iota + 1
	eagerFrameArray
)

type eagerContainerFrame struct {
	kind eagerFrameKind
	obj  map[string]interface{}
	arr  []interface{}
	key  string
}

// astInterfaceSink materializes Go interface{} values from jsonscan.Machine's
// ModeEventSink without duplicating JSON container grammar or building an
// intermediate document-wide OptDec tape.
type astInterfaceSink struct {
	useNumber bool
	rootVal   interface{}
	sp        int
	inline    [32]eagerContainerFrame
	ext       []eagerContainerFrame
}

func (s *astInterfaceSink) frameAt(idx int) *eagerContainerFrame {
	if idx < len(s.inline) {
		return &s.inline[idx]
	}
	return &s.ext[idx-len(s.inline)]
}

func (s *astInterfaceSink) pushFrame(kind eagerFrameKind) {
	if s.sp < len(s.inline) {
		s.inline[s.sp] = eagerContainerFrame{kind: kind}
	} else {
		extIdx := s.sp - len(s.inline)
		if extIdx < len(s.ext) {
			s.ext[extIdx] = eagerContainerFrame{kind: kind}
		} else {
			s.ext = append(s.ext, eagerContainerFrame{kind: kind})
		}
	}
	s.sp++
}

func (s *astInterfaceSink) emitValue(v interface{}) error {
	if s.sp == 0 {
		s.rootVal = v
		return nil
	}
	top := s.frameAt(s.sp - 1)
	if top.kind == eagerFrameArray {
		if top.arr == nil {
			top.arr = make([]interface{}, 0, 4)
		}
		top.arr = append(top.arr, v)
		return nil
	}
	if top.obj == nil {
		top.obj = make(map[string]interface{}, 8)
	}
	top.obj[top.key] = v
	return nil
}

func (s *astInterfaceSink) OnNull() error {
	return s.emitValue(nil)
}

func (s *astInterfaceSink) OnBool(v bool) error {
	return s.emitValue(v)
}

func (s *astInterfaceSink) OnString(v string) error {
	return s.emitValue(v)
}

func (s *astInterfaceSink) OnNumber(rawSpan string, lexRes jsonscan.LexNumberResult) error {
	if s.useNumber {
		return s.emitValue(json.Number(rawSpan))
	}
	switch lexRes.HintKind {
	case jsonscan.NumberHintUint:
		return s.emitValue(float64(lexRes.HintBits))
	case jsonscan.NumberHintSint:
		if lexRes.NegZero {
			return s.emitValue(math.Copysign(0, -1))
		}
		return s.emitValue(float64(int64(lexRes.HintBits)))
	case jsonscan.NumberHintFloat:
		return s.emitValue(math.Float64frombits(lexRes.HintBits))
	}
	f, err := number.ParseGoFloat64(rawSpan)
	if err != nil {
		return err
	}
	return s.emitValue(f)
}

func (s *astInterfaceSink) OnObjectBegin() (jsonscan.EventContainerAction, error) {
	s.pushFrame(eagerFrameObject)
	return jsonscan.EventContainerContinue, nil
}

func (s *astInterfaceSink) OnObjectKey(key string) error {
	s.frameAt(s.sp - 1).key = key
	return nil
}

func (s *astInterfaceSink) OnObjectEnd() error {
	s.sp--
	f := s.frameAt(s.sp)
	m := f.obj
	f.obj = nil
	f.key = ""
	if m == nil {
		m = map[string]interface{}{}
	}
	return s.emitValue(m)
}

func (s *astInterfaceSink) OnArrayBegin() (jsonscan.EventContainerAction, error) {
	s.pushFrame(eagerFrameArray)
	return jsonscan.EventContainerContinue, nil
}

func (s *astInterfaceSink) OnArrayEnd() error {
	s.sp--
	f := s.frameAt(s.sp)
	a := f.arr
	f.arr = nil
	if a == nil {
		a = []interface{}{}
	}
	return s.emitValue(a)
}

func parseEagerInterface(src string, useNumber bool) (consumed int, val interface{}, errPos int, perr types.ParsingError, numErr error) {
	m := acquireASTScanMachine()
	m.Reset(jsonscan.ASTEventProfile(useNumber), jsonscan.ModeEventSink)
	var sink astInterfaceSink
	sink.useNumber = useNumber
	m.ConfigureEventSink(&sink)
	res := m.Step(src, true)
	switch res.Reason {
	case jsonscan.StopDone:
		v := sink.rootVal
		releaseASTScanMachine(m)
		return res.Consumed, v, 0, 0, nil
	case jsonscan.StopUserAbort:
		uerr := m.SinkErr()
		// The interface sink only aborts on number conversion. Check the syntax
		// of this value before returning the conversion error.
		m.Reset(jsonscan.ASTEventProfile(useNumber), jsonscan.ModeValidateOnly)
		checked := m.Step(src, true)
		releaseASTScanMachine(m)
		if checked.Reason != jsonscan.StopDone {
			return 0, nil, checked.ErrorOffset, mapScanErrorToAST(checked.Code), nil
		}
		return 0, nil, res.Consumed, 0, uerr
	default:
		releaseASTScanMachine(m)
		return 0, nil, res.ErrorOffset, mapScanErrorToAST(res.Code), nil
	}
}

const (
	maxPooledASTWorkStackCap = 4096
	unescArenaMaxItem        = 512
	unescArenaChunkCap       = 2048
)

type (
	exactNodes1 struct {
		hdr   linkedNodes
		elems [1]Node
	}
	exactNodes2 struct {
		hdr   linkedNodes
		elems [2]Node
	}
	exactNodes3 struct {
		hdr   linkedNodes
		elems [3]Node
	}
	exactNodes4 struct {
		hdr   linkedNodes
		elems [4]Node
	}
	exactNodes6 struct {
		hdr   linkedNodes
		elems [6]Node
	}
	exactNodes8 struct {
		hdr   linkedNodes
		elems [8]Node
	}

	exactPairs1 struct {
		hdr   linkedPairs
		elems [1]Pair
	}
	exactPairs2 struct {
		hdr   linkedPairs
		elems [2]Pair
	}
	exactPairs3 struct {
		hdr   linkedPairs
		elems [3]Pair
	}
	exactPairs4 struct {
		hdr   linkedPairs
		elems [4]Pair
	}
	exactPairs5 struct {
		hdr   linkedPairs
		elems [5]Pair
	}
	exactPairs6 struct {
		hdr   linkedPairs
		elems [6]Pair
	}
	exactPairs7 struct {
		hdr   linkedPairs
		elems [7]Pair
	}
	exactPairs8 struct {
		hdr   linkedPairs
		elems [8]Pair
	}
)

func allocExactArray(src []Node) *linkedNodes {
	n := len(src)
	switch n {
	case 1:
		b := new(exactNodes1)
		b.elems[0] = src[0]
		b.hdr.head = b.elems[:1:1]
		b.hdr.size = 1
		return &b.hdr
	case 2:
		b := new(exactNodes2)
		b.elems[0] = src[0]
		b.elems[1] = src[1]
		b.hdr.head = b.elems[:2:2]
		b.hdr.size = 2
		return &b.hdr
	case 3:
		b := new(exactNodes3)
		copy(b.elems[:], src)
		b.hdr.head = b.elems[:3:3]
		b.hdr.size = 3
		return &b.hdr
	case 4:
		b := new(exactNodes4)
		copy(b.elems[:], src)
		b.hdr.head = b.elems[:4:4]
		b.hdr.size = 4
		return &b.hdr
	case 5, 6:
		b := new(exactNodes6)
		copy(b.elems[:n], src)
		b.hdr.head = b.elems[:n:n]
		b.hdr.size = n
		return &b.hdr
	case 7, 8:
		b := new(exactNodes8)
		copy(b.elems[:n], src)
		b.hdr.head = b.elems[:n:n]
		b.hdr.size = n
		return &b.hdr
	default:
		head := make([]Node, n)
		copy(head, src)
		return &linkedNodes{head: head, size: n}
	}
}

func allocExactObject(src []Pair) *linkedPairs {
	n := len(src)
	switch n {
	case 1:
		b := new(exactPairs1)
		b.elems[0] = src[0]
		b.hdr.head = b.elems[:1:1]
		b.hdr.size = 1
		return &b.hdr
	case 2:
		b := new(exactPairs2)
		b.elems[0] = src[0]
		b.elems[1] = src[1]
		b.hdr.head = b.elems[:2:2]
		b.hdr.size = 2
		return &b.hdr
	case 3:
		b := new(exactPairs3)
		copy(b.elems[:], src)
		b.hdr.head = b.elems[:3:3]
		b.hdr.size = 3
		return &b.hdr
	case 4:
		b := new(exactPairs4)
		copy(b.elems[:], src)
		b.hdr.head = b.elems[:4:4]
		b.hdr.size = 4
		return &b.hdr
	case 5:
		b := new(exactPairs5)
		copy(b.elems[:], src)
		b.hdr.head = b.elems[:5:5]
		b.hdr.size = 5
		return &b.hdr
	case 6:
		b := new(exactPairs6)
		copy(b.elems[:], src)
		b.hdr.head = b.elems[:6:6]
		b.hdr.size = 6
		return &b.hdr
	case 7:
		b := new(exactPairs7)
		copy(b.elems[:], src)
		b.hdr.head = b.elems[:7:7]
		b.hdr.size = 7
		return &b.hdr
	case 8:
		b := new(exactPairs8)
		copy(b.elems[:], src)
		b.hdr.head = b.elems[:8:8]
		b.hdr.size = 8
		return &b.hdr
	default:
		head := make([]Pair, n)
		copy(head, src)
		hdr := &linkedPairs{head: head, size: n}
		if n > _Threshold_Index {
			hdr.BuildIndex()
		}
		return hdr
	}
}

type eagerWorkBuf struct {
	nodes    []Node
	pairs    []Pair
	nodeHigh int
	pairHigh int
	unesc    []byte // append-only chunk for small escaped strings; NEVER reused across parses
}

func (b *eagerWorkBuf) unquoteSmall(s string) (string, types.ParsingError) {
	n := len(s)
	if n > unescArenaMaxItem {
		return unquote.String(s)
	}
	if cap(b.unesc)-len(b.unesc) < n+8 {
		b.unesc = make([]byte, 0, unescArenaChunkCap)
	}
	off := len(b.unesc)
	dst := b.unesc[off:off:cap(b.unesc)]
	if err := unquote.IntoBytes(s, &dst); err != 0 {
		if err == types.ERR_EOF {
			// Fallback when compat unquote expands invalid UTF-8 bytes beyond remaining arena space.
			return unquote.String(s)
		}
		return "", err
	}
	b.unesc = b.unesc[:off+len(dst)]
	if len(dst) == 0 {
		return "", 0
	}
	return rt.Mem2Str(dst), 0
}

var eagerWorkBufPool = sync.Pool{
	New: func() interface{} {
		return &eagerWorkBuf{}
	},
}

func acquireEagerWorkBuf() *eagerWorkBuf {
	return eagerWorkBufPool.Get().(*eagerWorkBuf)
}

func releaseEagerWorkBuf(b *eagerWorkBuf) {
	if b.nodeHigh > 0 {
		s := b.nodes[:b.nodeHigh]
		for i := range s {
			s[i] = Node{}
		}
	}
	if b.pairHigh > 0 {
		s := b.pairs[:b.pairHigh]
		for i := range s {
			s[i] = Pair{}
		}
	}
	if cap(b.nodes) > maxPooledASTWorkStackCap {
		b.nodes = nil
	} else {
		b.nodes = b.nodes[:0]
	}
	if cap(b.pairs) > maxPooledASTWorkStackCap {
		b.pairs = nil
	} else {
		b.pairs = b.pairs[:0]
	}
	b.nodeHigh = 0
	b.pairHigh = 0
	b.unesc = nil
	eagerWorkBufPool.Put(b)
}
