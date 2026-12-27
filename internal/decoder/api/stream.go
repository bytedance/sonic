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

package api

import (
	"bytes"
	"io"
	"sync"

	"github.com/bytedance/sonic/internal/native"
	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/rt"
	"github.com/bytedance/sonic/internal/utils"
	"github.com/bytedance/sonic/option"
)

var (
	minLeftBufferShift uint = 1
)

const maxConsecutiveEmptyReads = 100

// StreamDecoder is the decoder context object for streaming input.
type StreamDecoder struct {
	r       io.Reader
	buf     []byte
	scanp   int
	scanned int64
	err     error
	readErr error
	// Keep short unread tails inline so the pooled read buffer can be recycled.
	// Longer tails allocate a detached slice; detached marks buffers not owned by bufPool.
	space    [7]byte
	detached bool
	Decoder
}

var bufPool = sync.Pool{
	New: func() interface{} {
		return make([]byte, 0, option.DefaultDecoderBufferSize)
	},
}

func freeBytes(buf []byte) {
	if rt.CanSizeResue(cap(buf)) {
		bufPool.Put(buf[:0])
	}
}

// NewStreamDecoder adapts to encoding/json.NewDecoder API.
//
// NewStreamDecoder returns a new decoder that reads from r.
func NewStreamDecoder(r io.Reader) *StreamDecoder {
	return &StreamDecoder{r: r}
}

// Decode decodes input stream into val with corresponding data.
// Redundantly bytes may be read and left in its buffer, and can be used at next call.
// Either io error from underlying io.Reader (except io.EOF)
// or syntax error from data will be recorded and stop subsequently decoding.
func (self *StreamDecoder) Decode(val interface{}) (err error) {
	if self.err != nil {
		return self.err
	}
	pos, c, err := self.peek()
	if err != nil {
		return err
	}
	switch c {
	case '{', '[', '"', 't', 'f', 'n', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
	default:
		self.setErr(SyntaxError{Src: string(self.buf), Pos: pos, Code: types.ERR_INVALID_CHAR})
		return self.err
	}

	var s = pos
	var e int
	if c == '-' || ('0' <= c && c <= '9') {
		for {
			e = scanNumberEnd(self.buf, s)
			if e < len(self.buf) {
				break
			}
			more, rerr := self.readMoreNumber()
			if rerr != nil {
				self.setErr(rerr)
				return self.err
			}
			if !more {
				break
			}
		}
	} else {
	try_skip:
		e = len(self.buf)
		var src = rt.Mem2Str(self.buf[s:e])
		// try skip
		var x = 0
		if y := native.SkipOneFast(&src, &x); y < 0 {
			if types.ParsingError(-y) == types.ERR_EOF {
				if self.readMore() {
					goto try_skip
				}
				return self.err
			}
			self.setErr(SyntaxError{Pos: s + x, Src: string(self.buf), Code: types.ParsingError(-y)})
			return self.err
		} else {
			s = y + s
			e = x + s
		}
	}

	// must copy string here for safety
	self.Decoder.Reset(string(self.buf[s:e]))
	err = self.Decoder.Decode(val)
	if err != nil {
		self.setErr(err)
		return
	}

	// Keep Buffered at the exact value boundary. A short whitespace-only
	// suffix fits inline so the pooled read buffer can be recycled without copying.
	tail := self.buf[e:]
	if len(tail) == 0 || (len(tail) <= len(self.space) && onlySpace(tail)) {
		self.detachTail(e)
	} else {
		self.buf = self.buf[:copy(self.buf, tail)]
		self.scanned += int64(e)
		self.scanp = 0
	}

	return self.err
}

func onlySpace(tail []byte) bool {
	for _, c := range tail {
		if !utils.IsSpace(c) {
			return false
		}
	}
	return true
}

func scanNumberEnd(buf []byte, s int) int {
	i := s
	if i < len(buf) && buf[i] == '-' {
		i++
	}
	if i < len(buf) && buf[i] == '0' {
		i++
	} else {
		for i < len(buf) && '0' <= buf[i] && buf[i] <= '9' {
			i++
		}
	}
	if i < len(buf) && buf[i] == '.' {
		i++
		for i < len(buf) && '0' <= buf[i] && buf[i] <= '9' {
			i++
		}
	}
	if i < len(buf) && (buf[i] == 'e' || buf[i] == 'E') {
		i++
		if i < len(buf) && (buf[i] == '+' || buf[i] == '-') {
			i++
		}
		for i < len(buf) && '0' <= buf[i] && buf[i] <= '9' {
			i++
		}
	}
	return i
}

// InputOffset returns the input stream byte offset of the current decoder position.
// The offset gives the location of the end of the most recently returned token and the beginning of the next token.
func (self *StreamDecoder) InputOffset() int64 {
	return self.scanned + int64(self.scanp)
}

// Buffered returns a reader of the data remaining in the Decoder's buffer.
// The reader is valid until the next call to Decode.
func (self *StreamDecoder) Buffered() io.Reader {
	return bytes.NewReader(self.buf[self.scanp:])
}

// More reports whether there is another element in the
// current array or object being parsed.
func (self *StreamDecoder) More() bool {
	if self.err != nil {
		return false
	}
	pos, c, err := self.peek()
	if err != nil {
		return false
	}
	self.scanp = pos
	return c != ']' && c != '}'
}

func (self *StreamDecoder) readFromReader() (int, error) {
	if self.readErr != nil {
		err := self.readErr
		self.readErr = nil
		return 0, err
	}
	l := len(self.buf)
	for i := 0; i < maxConsecutiveEmptyReads; i++ {
		n, err := self.r.Read(self.buf[l:cap(self.buf)])
		self.buf = self.buf[:l+n]
		if n > 0 {
			if err != nil {
				self.readErr = err
			}
			return n, nil
		}
		if err != nil {
			return 0, err
		}
	}
	return 0, io.ErrNoProgress
}

func (self *StreamDecoder) readMore() bool {
	if self.err != nil {
		return false
	}

	for {
		// Grow buffer if not large enough.
		l := len(self.buf)
		realloc(&self.buf)

		_, err := self.readFromReader()

		for i := l; i < len(self.buf); i++ {
			if !utils.IsSpace(self.buf[i]) {
				return true
			}
		}

		// buffer has been scanned, now report any error
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			self.setErr(err)
			return false
		}
	}
}

func (self *StreamDecoder) readMoreNumber() (more bool, err error) {
	realloc(&self.buf)
	n, rerr := self.readFromReader()
	if n > 0 {
		return true, nil
	}
	if rerr == io.EOF {
		return false, nil
	}
	return false, rerr
}

func (self *StreamDecoder) detachTail(start int) {
	tail := self.buf[start:]
	self.scanned += int64(start)
	self.scanp = 0
	if len(tail) == 0 {
		if !self.detached {
			freeBytes(self.buf)
		}
		self.buf = nil
		self.detached = false
		return
	}
	if self.detached {
		self.buf = tail
		return
	}
	mem := self.buf
	self.buf = append(self.space[:0], tail...)
	self.detached = true
	freeBytes(mem)
}

func (self *StreamDecoder) setErr(err error) {
	self.err = err
	self.detachTail(self.scanp)
}

func (self *StreamDecoder) peek() (int, byte, error) {
	var err error
	pos := self.scanp
	for {
		for ; pos < len(self.buf); pos++ {
			if !utils.IsSpace(self.buf[pos]) {
				return pos, self.buf[pos], nil
			}
		}
		// buffer has been scanned, now report any error
		if err != nil {
			self.setErr(err)
			return 0, 0, err
		}
		pos -= self.scanp
		err = self.refill()
	}
}

func (self *StreamDecoder) refill() error {
	// Make room to read more into the buffer.
	// First slide down data already consumed, restoring a pooled buffer if detached.
	needRealloc := true
	if self.detached {
		tail := self.buf[self.scanp:]
		self.scanned += int64(self.scanp)
		self.scanp = 0
		buf := bufPool.Get().([]byte)
		if cap(buf) < len(tail) {
			freeBytes(buf)
			buf = make([]byte, len(tail), len(tail)*2)
			copy(buf, tail)
			needRealloc = false
		} else {
			buf = append(buf[:0], tail...)
		}
		self.buf = buf
		self.detached = false
	} else if self.scanp > 0 {
		self.scanned += int64(self.scanp)
		n := copy(self.buf, self.buf[self.scanp:])
		self.buf = self.buf[:n]
		self.scanp = 0
	}

	// Grow buffer if not large enough.
	if needRealloc {
		realloc(&self.buf)
	}

	// Read. Delay error for next iteration (after scan).
	_, err := self.readFromReader()
	return err
}

func realloc(buf *[]byte) bool {
	l := uint(len(*buf))
	c := uint(cap(*buf))
	if c == 0 {
		*buf = bufPool.Get().([]byte)
		return true
	}
	if c-l <= c>>minLeftBufferShift {
		e := l + (l >> minLeftBufferShift)
		if e <= c {
			e = c * 2
		}
		tmp := make([]byte, l, e)
		copy(tmp, *buf)
		*buf = tmp
		return true
	}
	return false
}
