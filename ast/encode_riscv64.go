//go:build riscv64 && go1.21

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

package ast

import (
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/riscv/rt"
	"github.com/bytedance/sonic/option"
)

func quoteString(e *[]byte, s string) {
	*e = append(*e, '"')
	start := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			if rt.SafeSet[b] {
				i++
				continue
			}
			if start < i {
				*e = append(*e, s[start:i]...)
			}
			*e = append(*e, '\\')
			switch b {
			case '\\', '"':
				*e = append(*e, b)
			case '\n':
				*e = append(*e, 'n')
			case '\r':
				*e = append(*e, 'r')
			case '\t':
				*e = append(*e, 't')
			default:
				// This encodes bytes < 0x20 except for \t, \n and \r.
				// If escapeHTML is set, it also escapes <, >, and &
				// because they can lead to security holes when
				// user-controlled strings are rendered into JSON
				// and served to some browsers.
				*e = append(*e, `u00`...)
				*e = append(*e, rt.Hex[b>>4])
				*e = append(*e, rt.Hex[b&0xF])
			}
			i++
			start = i
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		// if c == utf8.RuneError && size == 1 {
		//     if start < i {
		//         e.Write(s[start:i])
		//     }
		//     e.WriteString(`\ufffd`)
		//     i += size
		//     start = i
		//     continue
		// }
		if c == '\u2028' || c == '\u2029' {
			if start < i {
				*e = append(*e, s[start:i]...)
			}
			*e = append(*e, `\u202`...)
			*e = append(*e, rt.Hex[c&0xF])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		*e = append(*e, s[start:]...)
	}
	*e = append(*e, '"')
}

var bytesPool = sync.Pool{}

func (self *Node) MarshalJSON() ([]byte, error) {
	if self == nil {
		return bytesNull, nil
	}

	// fast path for raw node.
	if self.t&_V_SHARED != 0 {
		sr := (*sharedRawNode)(self.p)
		if vt := atomic.LoadInt64(&sr.val.t); vt != 0 {
			return sr.val.MarshalJSON()
		}
		return []byte(sr.raw), nil
	}
	if self.t&_V_RAW != 0 {
		return []byte(self.toString()), nil
	}

	buf := newBuffer()
	err := self.encode(buf)
	if err != nil {
		freeBuffer(buf)
		return nil, err
	}
	var ret []byte
	if !rt.CanSizeResue(cap(*buf)) {
		ret = *buf
	} else {
		ret = rt.CloneBytesNoZero(*buf)
		freeBuffer(buf)
	}
	return ret, err
}

func newBuffer() *[]byte {
	if ret := bytesPool.Get(); ret != nil {
		return ret.(*[]byte)
	} else {
		buf := make([]byte, 0, option.DefaultAstBufferSize)
		return &buf
	}
}

func freeBuffer(buf *[]byte) {
	if !rt.CanSizeResue(cap(*buf)) {
		return
	}
	*buf = (*buf)[:0]
	bytesPool.Put(buf)
}

func (self *Node) encode(buf *[]byte) error {
	return self.encodeFast(buf, self.t)
}

func (self *Node) encodeFast(buf *[]byte, t types.ValueType) error {
	if t&_V_SHARED != 0 {
		sr := (*sharedRawNode)(self.p)
		if vt := atomic.LoadInt64(&sr.val.t); vt != 0 {
			return sr.val.encodeFast(buf, vt)
		}
		*buf = append(*buf, sr.raw...)
		return nil
	}
	if t&_V_RAW != 0 {
		*buf = append(*buf, self.toString()...)
		return nil
	}
	switch int(t & _MASK_LAZY) {
	case V_NONE:
		return ErrNotExist
	case V_ERROR:
		return self.Check()
	case V_NULL:
		*buf = append(*buf, strNull...)
		return nil
	case V_TRUE:
		*buf = append(*buf, bytesTrue...)
		return nil
	case V_FALSE:
		*buf = append(*buf, bytesFalse...)
		return nil
	case V_ARRAY:
		return self.encodeArray(buf)
	case V_OBJECT:
		return self.encodeObject(buf)
	case V_STRING:
		if self.l == 0 {
			*buf = append(*buf, '"', '"')
			return nil
		}
		quote(buf, self.toString())
		return nil
	case V_NUMBER:
		*buf = append(*buf, self.toString()...)
		return nil
	case V_ANY:
		return self.encodeInterface(buf)
	default:
		return ErrUnsupportType
	}
}

func (self *Node) encodeNull(buf *[]byte) error {
	*buf = append(*buf, strNull...)
	return nil
}

func (self *Node) encodeTrue(buf *[]byte) error {
	*buf = append(*buf, bytesTrue...)
	return nil
}

func (self *Node) encodeFalse(buf *[]byte) error {
	*buf = append(*buf, bytesFalse...)
	return nil
}

func (self *Node) encodeNumber(buf *[]byte) error {
	str := self.toString()
	*buf = append(*buf, str...)
	return nil
}

func (self *Node) encodeString(buf *[]byte) error {
	if self.l == 0 {
		*buf = append(*buf, '"', '"')
		return nil
	}

	quote(buf, self.toString())
	return nil
}

func (self *Node) encodeArray(buf *[]byte) error {
	if self.isLazy() {
		if err := self.skipAllIndex(); err != nil {
			return err
		}
	}

	nb := self.len()
	if nb == 0 {
		*buf = append(*buf, bytesArray...)
		return nil
	}

	*buf = append(*buf, '[')

	s := (*linkedNodes)(self.p)
	if s == nil {
		*buf = append(*buf, ']')
		return nil
	}
	head := s.head
	if s.size == nb && nb <= len(head) {
		head = head[:nb]
		var started bool
		for i := range head {
			n := &head[i]
			t := n.t
			if t == _V_NONE || t == V_ERROR || (t&_V_SHARED != 0 && !n.Exists()) {
				continue
			}
			if started {
				*buf = append(*buf, ',')
			}
			started = true
			if err := n.encodeFast(buf, t); err != nil {
				return err
			}
		}
		*buf = append(*buf, ']')
		return nil
	}

	total := s.visibleSlots(nb)
	headCap := len(head)
	headLen := total
	if headLen > headCap {
		headLen = headCap
	}
	head = head[:headLen]

	var started bool
	for i := range head {
		n := &head[i]
		t := n.t
		if t == _V_NONE || t == V_ERROR || (t&_V_SHARED != 0 && !n.Exists()) {
			continue
		}
		if started {
			*buf = append(*buf, ',')
		}
		started = true
		if err := n.encodeFast(buf, t); err != nil {
			return err
		}
	}
	if total > headCap && s.extra != nil {
		rem := total - headCap
		for _, chunk := range s.extra.tail {
			limit := rem
			if limit > _DEFAULT_NODE_CAP {
				limit = _DEFAULT_NODE_CAP
			}
			for j := 0; j < limit; j++ {
				n := &chunk[j]
				t := n.t
				if t == _V_NONE || t == V_ERROR || (t&_V_SHARED != 0 && !n.Exists()) {
					continue
				}
				if started {
					*buf = append(*buf, ',')
				}
				started = true
				if err := n.encodeFast(buf, t); err != nil {
					return err
				}
			}
			rem -= limit
			if rem <= 0 {
				break
			}
		}
	}

	*buf = append(*buf, ']')
	return nil
}

func (self *Pair) encode(buf *[]byte) error {
	if len(self.Key) == 0 {
		*buf = append(*buf, '"', '"', ':')
		return self.Value.encode(buf)
	}

	quoteKey(buf, self.Key)
	return self.Value.encode(buf)
}

func (self *Node) encodeObject(buf *[]byte) error {
	if self.isLazy() {
		if err := self.skipAllKey(); err != nil {
			return err
		}
	}

	nb := self.len()
	if nb == 0 {
		*buf = append(*buf, bytesObject...)
		return nil
	}

	*buf = append(*buf, '{')

	s := (*linkedPairs)(self.p)
	if s == nil {
		*buf = append(*buf, '}')
		return nil
	}
	head := s.head
	if s.size == nb && nb <= len(head) {
		head = head[:nb]
		var started bool
		for i := range head {
			n := &head[i]
			t := n.Value.t
			if t == _V_NONE || t == V_ERROR || (t&_V_SHARED != 0 && !n.Value.Exists()) {
				continue
			}
			if started {
				*buf = append(*buf, ',')
			}
			started = true
			if len(n.Key) == 0 {
				*buf = append(*buf, '"', '"', ':')
			} else {
				quoteKey(buf, n.Key)
			}
			if err := n.Value.encodeFast(buf, t); err != nil {
				return err
			}
		}
		*buf = append(*buf, '}')
		return nil
	}

	total := s.visibleSlots(nb)
	headCap := len(head)
	headLen := total
	if headLen > headCap {
		headLen = headCap
	}
	head = head[:headLen]

	var started bool
	for i := range head {
		n := &head[i]
		t := n.Value.t
		if t == _V_NONE || t == V_ERROR || (t&_V_SHARED != 0 && !n.Value.Exists()) {
			continue
		}
		if started {
			*buf = append(*buf, ',')
		}
		started = true
		if len(n.Key) == 0 {
			*buf = append(*buf, '"', '"', ':')
		} else {
			quoteKey(buf, n.Key)
		}
		if err := n.Value.encodeFast(buf, t); err != nil {
			return err
		}
	}
	if total > headCap && s.extra != nil {
		rem := total - headCap
		for _, chunk := range s.extra.tail {
			limit := rem
			if limit > _DEFAULT_NODE_CAP {
				limit = _DEFAULT_NODE_CAP
			}
			for j := 0; j < limit; j++ {
				n := &chunk[j]
				t := n.Value.t
				if t == _V_NONE || t == V_ERROR || (t&_V_SHARED != 0 && !n.Value.Exists()) {
					continue
				}
				if started {
					*buf = append(*buf, ',')
				}
				started = true
				if len(n.Key) == 0 {
					*buf = append(*buf, '"', '"', ':')
				} else {
					quoteKey(buf, n.Key)
				}
				if err := n.Value.encodeFast(buf, t); err != nil {
					return err
				}
			}
			rem -= limit
			if rem <= 0 {
				break
			}
		}
	}

	*buf = append(*buf, '}')
	return nil
}
