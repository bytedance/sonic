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
	if cap(buf) > 0 && rt.CanSizeResue(cap(buf)) {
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
func (self *StreamDecoder) Decode(val interface{}) error {
	if self.err != nil {
		if !self.detached && self.buf != nil {
			self.detachTail(self.scanp)
		}
		return self.err
	}

	s, err := self.peek(self.scanp)
	if err != nil {
		self.setErr(err)
		return err
	}

	e, err := self.valueEnd(s)
	if err != nil {
		self.setErr(err)
		return err
	}

	// Decoded strings may outlive the pooled buffer.
	self.Decoder.Reset(string(self.buf[s:e]))
	if err := self.Decoder.Decode(val); err != nil {
		self.setErr(err)
		return err
	}

	// Keep Buffered at the exact value boundary. A short whitespace-only suffix
	// fits inline so the pooled read buffer can be recycled without allocating a separate slice.
	tail := self.buf[e:]
	if len(tail) <= len(self.space) && onlySpace(tail) {
		self.detachTail(e)
	} else if e < len(tail) {
		self.scanp = e
	} else {
		self.buf = self.buf[:copy(self.buf, tail)]
		self.scanned += int64(e)
		self.scanp = 0
	}

	return nil
}

func (self *StreamDecoder) valueEnd(s int) (int, error) {
	switch self.buf[s] {
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return self.numberEnd(s)
	case 't':
		return self.literalEnd(s, "true")
	case 'f':
		return self.literalEnd(s, "false")
	case 'n':
		return self.literalEnd(s, "null")
	case '{', '[', '"':
	default:
		return s, self.invalid(s)
	}

	for {
		src := rt.Mem2Str(self.buf[s:])
		x := 0
		y := native.SkipOneFast(&src, &x)
		if y >= 0 {
			return s + x, nil
		}
		if code := types.ParsingError(-y); code != types.ERR_EOF {
			return s + x, SyntaxError{
				Pos:  s + x - self.scanp,
				Src:  string(self.buf[self.scanp:]),
				Code: code,
			}
		}
		if _, err := self.peek(len(self.buf)); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return s, err
		}
	}
}

func (self *StreamDecoder) literalEnd(s int, lit string) (int, error) {
	for i := 1; i < len(lit); i++ {
		p := s + i
		if p == len(self.buf) {
			if err := self.refill(); err != nil {
				if err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				return p, err
			}
		}
		if self.buf[p] != lit[i] {
			return p, self.invalid(p)
		}
	}
	return s + len(lit), nil
}

func (self *StreamDecoder) numberEnd(i int) (int, error) {
	const (
		integer = iota
		fraction
		exponent
		signedExponent
	)

	if self.buf[i] == '-' {
		i++
	}

	part, start := integer, i
	for {
		if i == len(self.buf) {
			if err := self.refill(); err != nil {
				if err != io.EOF {
					return i, err
				}
				if i == start {
					return i, io.ErrUnexpectedEOF
				}
				return i, nil
			}
		}

		c := self.buf[i]
		switch {
		case '0' <= c && c <= '9':
			if part == integer && i > start && self.buf[start] == '0' {
				return i, nil
			}
			i++
			continue
		case i == start:
			if part != exponent || (c != '+' && c != '-') {
				return i, self.invalid(i)
			}
			part = signedExponent
		case c == '.' && part == integer:
			part = fraction
		case (c == 'e' || c == 'E') && part < exponent:
			part = exponent
		default:
			return i, nil
		}

		i++
		start = i
	}
}

func (self *StreamDecoder) invalid(pos int) error {
	return SyntaxError{
		Pos:  pos - self.scanp,
		Src:  string(self.buf[self.scanp:]),
		Code: types.ERR_INVALID_CHAR,
	}
}

func onlySpace(tail []byte) bool {
	for _, c := range tail {
		if !utils.IsSpace(c) {
			return false
		}
	}
	return true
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
	pos, err := self.peek(self.scanp)
	if err != nil {
		// Preserve buffered unread bytes in place so an earlier Buffered()
		// reader stays valid until the next Decode call.
		self.err = err
		if len(self.buf) == 0 {
			self.detachTail(0)
		}
		return false
	}
	self.scanp = pos
	c := self.buf[pos]
	return c != ']' && c != '}'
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

func (self *StreamDecoder) peek(pos int) (int, error) {
	for {
		for ; pos < len(self.buf); pos++ {
			if !utils.IsSpace(self.buf[pos]) {
				return pos, nil
			}
		}
		if err := self.refill(); err != nil {
			return 0, err
		}
	}
}

func (self *StreamDecoder) refill() error {
	if self.readErr != nil {
		err := self.readErr
		self.readErr = nil
		return err
	}

	n := len(self.buf)
	if self.detached || self.buf == nil {
		b := bufPool.Get().([]byte)
		if cap(b) <= n {
			freeBytes(b)
			b = make([]byte, 0, 2*n)
		}
		self.buf = append(b[:0], self.buf...)
		self.detached = false
	} else if c := cap(self.buf); c-n <= c/2 {
		b := make([]byte, n, 2*c)
		copy(b, self.buf)
		self.buf = b
	}

	for i := 0; i < maxConsecutiveEmptyReads; i++ {
		m, err := self.r.Read(self.buf[n:cap(self.buf)])
		if m > 0 {
			self.buf = self.buf[:n+m]
			self.readErr = err
			return nil
		}
		if err != nil {
			return err
		}
	}
	return io.ErrNoProgress
}
