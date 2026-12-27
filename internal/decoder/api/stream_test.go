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
	"encoding/json"
	"io"
	"io/ioutil"
	"strings"
	"testing"

	"github.com/bytedance/sonic/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	DefaultBufferSize = option.DefaultDecoderBufferSize
	_Single_JSON      = `{` + `"aaaaa":"` + strings.Repeat("b", int(DefaultBufferSize)) + `"}` + strings.Repeat(" ", int(DefaultBufferSize)) + `{`
	_Double_JSON      = `{"aaaaa":"` + strings.Repeat("b", int(DefaultBufferSize)) + `"}` + strings.Repeat(" ", int(DefaultBufferSize)) + `{"11111":"` + strings.Repeat("2", int(DefaultBufferSize)) + `"}`
	_Triple_JSON      = `{"aaaaa":"` + strings.Repeat("b", int(DefaultBufferSize)) + `"}{ } {"11111":"` +
		strings.Repeat("2", int(DefaultBufferSize)) + `"} b {}`
	_SMALL_JSON = `{"a":"b"} [1] {"c":"d"} [2]`
)

func TestStreamError(t *testing.T) {
	var qs = []string{
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"}`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `""}`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":}`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":]`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":1x`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":1x}`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":1x]`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":t`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":t}`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":true]`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":f`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":f}`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":false]`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":n`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":n}`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":null]`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":"`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":"a`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":"a}`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":"a"`,
		`{` + strings.Repeat(" ", int(DefaultBufferSize)) + `"":"a"]`,
	}

	for i, q := range qs {
		var qq = []byte(q[:int(DefaultBufferSize)] + strings.Repeat(" ", i*100) + q[int(DefaultBufferSize):])
		var obj interface{}
		require.NotNil(t, NewStreamDecoder(bytes.NewReader(qq)).Decode(&obj))
	}
}

func TestReaderError(t *testing.T) {
	err := &SyntaxError{}
	t.Run("middle", func(t *testing.T) {
		er := &ErrReader{err: err, src: `{"a":1` + strings.Repeat(" ", int(option.DefaultDecoderBufferSize))}
		dc := NewStreamDecoder(er)
		var v interface{}
		e2 := dc.Decode(&v)
		if e2 != err {
			t.Fail()
		}
	})
	t.Run("after", func(t *testing.T) {
		er := &ErrReader{err: err, src: `{"a":1}` + strings.Repeat(" ", int(option.DefaultDecoderBufferSize))}
		dc := NewStreamDecoder(er)
		var v interface{}
		e2 := dc.Decode(&v)
		if e2 != nil {
			t.Fail()
		}
		e3 := dc.Decode(&v)
		if e3 != err {
			t.Fail()
		}
	})
}

type ErrReader struct {
	src  string
	read int
	err  error
}

func (er *ErrReader) Read(p []byte) (int, error) {
	if er.read >= len(er.src) {
		return 0, er.err
	}
	n := copy(p, []byte(er.src[er.read:]))
	er.read += n
	return n, nil
}

func TestDecodeEmpty(t *testing.T) {
	var str = ``
	var r1 = strings.NewReader(str)
	var v1 interface{}
	var d1 = json.NewDecoder(r1)
	var r2 = strings.NewReader(str)
	var v2 interface{}
	var d2 = NewStreamDecoder(r2)
	es1 := d1.Decode(&v1)
	ee1 := d2.Decode(&v2)
	assert.Equal(t, es1, ee1)
	assert.Equal(t, v1, v2)
}

func TestDecodeRecurse(t *testing.T) {
	var str = _Single_JSON
	var r1 = bytes.NewBufferString(str)
	var v1 interface{}
	var d1 = json.NewDecoder(r1)
	var r2 = bytes.NewBufferString(str)
	var v2 interface{}
	var d2 = NewStreamDecoder(r2)

	require.Equal(t, d1.More(), d2.More())
	es1 := d1.Decode(&v1)
	ee1 := d2.Decode(&v2)
	assert.Equal(t, es1, ee1)
	assert.Equal(t, v1, v2)

	require.Equal(t, d1.More(), d2.More())
	r1.WriteString(str[1:])
	r2.WriteString(str[1:])

	require.Equal(t, d1.More(), d2.More())
	es1 = d1.Decode(&v1)
	ee1 = d2.Decode(&v2)
	assert.Equal(t, es1, ee1)
	println(es1)
	assert.Equal(t, v1, v2)
	require.Equal(t, d1.More(), d2.More())
}

type HaltReader struct {
	halts map[int]bool
	buf   string
	p     int
}

func NewHaltReader(buf string, halts map[int]bool) *HaltReader {
	return &HaltReader{
		halts: halts,
		buf:   buf,
		p:     0,
	}
}

func (self *HaltReader) Read(p []byte) (int, error) {
	t := 0
	for t < len(p) {
		if self.p >= len(self.buf) {
			return t, io.EOF
		}
		if b, ok := self.halts[self.p]; b {
			self.halts[self.p] = false
			return t, nil
		} else if ok {
			delete(self.halts, self.p)
			return 0, nil
		}
		p[t] = self.buf[self.p]
		self.p++
		t++
	}
	return t, nil
}

func (self *HaltReader) Reset(buf string) {
	self.p = 0
	self.buf = buf
}

var testHalts = func() map[int]bool {
	return map[int]bool{
		1:  true,
		10: true,
		20: true}
}

func TestBuffered(t *testing.T) {
	var str = _Triple_JSON
	var r1 = NewHaltReader(str, testHalts())
	var v1 map[string]interface{}
	var d1 = json.NewDecoder(r1)

	var r2 = NewHaltReader(str, testHalts())
	var v2 map[string]interface{}
	var d2 = NewStreamDecoder(r2)

	require.Equal(t, d1.More(), d2.More())
	require.Nil(t, d1.Decode(&v1))
	require.Nil(t, d2.Decode(&v2))
	left1, err1 := ioutil.ReadAll(d1.Buffered())
	require.Nil(t, err1)
	left2, err2 := ioutil.ReadAll(d2.Buffered())
	require.Nil(t, err2)
	require.Equal(t, d1.InputOffset(), d2.InputOffset())
	min := len(left1)
	if min > len(left2) {
		min = len(left2)
	}
	require.Equal(t, left1[:min], left2[:min])

	require.Equal(t, d1.More(), d2.More())
	es4 := d1.Decode(&v1)
	ee4 := d2.Decode(&v2)
	assert.Equal(t, es4, ee4)
	println(str[d1.InputOffset()-5 : d1.InputOffset()+5])
	assert.Equal(t, d1.InputOffset(), d2.InputOffset())

	require.Equal(t, d1.More(), d2.More())
	es2 := d1.Decode(&v1)
	ee2 := d2.Decode(&v2)
	assert.Equal(t, es2, ee2)
	println(str[d1.InputOffset()-5 : d1.InputOffset()+5])
	assert.Equal(t, d1.InputOffset(), d2.InputOffset())
}

func BenchmarkDecodeStream_Std(b *testing.B) {
	b.Run("single", func(b *testing.B) {
		var str = _Single_JSON
		var r1 = bytes.NewBufferString(str)
		dc := json.NewDecoder(r1)
		for i := 0; i < b.N; i++ {
			var v1 map[string]interface{}
			e := dc.Decode(&v1)
			if e != nil {
				b.Fatal(e)
			}
			r1.WriteString(str[1:])
		}
	})

	b.Run("double", func(b *testing.B) {
		var str = _Double_JSON
		for i := 0; i < b.N; i++ {
			var r1 = strings.NewReader(str)
			var v1 map[string]interface{}
			dc := json.NewDecoder(r1)
			_ = dc.Decode(&v1)
			if dc.More() {
				_ = dc.Decode(&v1)
			}
		}
	})

	b.Run("4x", func(b *testing.B) {
		var str = _Double_JSON + strings.Repeat(" ", int(DefaultBufferSize-10)) + _Double_JSON
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			var r1 = strings.NewReader(str)
			var v1 map[string]interface{}
			dc := json.NewDecoder(r1)
			for dc.More() {
				e := dc.Decode(&v1)
				if e != nil {
					b.Fatal(e)
				}
			}
		}
	})

	b.Run("halt", func(b *testing.B) {
		var str = _Double_JSON
		for i := 0; i < b.N; i++ {
			var r1 = NewHaltReader(str, testHalts())
			var v1 map[string]interface{}
			dc := json.NewDecoder(r1)
			_ = dc.Decode(&v1)
		}
	})

	b.Run("small", func(b *testing.B) {
		var str = _SMALL_JSON
		for i := 0; i < b.N; i++ {
			var r1 = strings.NewReader(str)
			var v1 interface{}
			dc := json.NewDecoder(r1)
			for dc.More() {
				e := dc.Decode(&v1)
				if e != nil {
					b.Fatal(e)
				}
			}
		}
	})
}

// func BenchmarkDecodeError_Sonic(b *testing.B) {
//     var str = `\b测试1234`
//     for i:=0; i<b.N; i++ {
//         var v1 map[string]interface{}
//         _ = NewDecoder(str).Decode(&v1)
//     }
// }

func BenchmarkDecodeStream_Sonic(b *testing.B) {
	b.Run("single", func(b *testing.B) {
		var str = _Single_JSON
		var r1 = bytes.NewBufferString(str)
		dc := NewStreamDecoder(r1)
		for i := 0; i < b.N; i++ {
			var v1 map[string]interface{}
			e := dc.Decode(&v1)
			if e != nil {
				b.Fatal(e)
			}
			r1.WriteString(str[1:])
		}
	})

	b.Run("double", func(b *testing.B) {
		var str = _Double_JSON
		for i := 0; i < b.N; i++ {
			var r1 = strings.NewReader(str)
			var v1 map[string]interface{}
			dc := NewStreamDecoder(r1)
			_ = dc.Decode(&v1)
			if dc.More() {
				_ = dc.Decode(&v1)
			}
		}
	})

	b.Run("4x", func(b *testing.B) {
		var str = _Double_JSON + strings.Repeat(" ", int(DefaultBufferSize-10)) + _Double_JSON
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			var r1 = strings.NewReader(str)
			var v1 map[string]interface{}
			dc := NewStreamDecoder(r1)
			for dc.More() {
				e := dc.Decode(&v1)
				if e != nil {
					b.Fatal(e)
				}
			}
		}
	})

	b.Run("halt", func(b *testing.B) {
		var str = _Double_JSON
		for i := 0; i < b.N; i++ {
			var r1 = NewHaltReader(str, testHalts())
			var v1 map[string]interface{}
			dc := NewStreamDecoder(r1)
			_ = dc.Decode(&v1)
		}
	})

	b.Run("small", func(b *testing.B) {
		var str = _SMALL_JSON
		for i := 0; i < b.N; i++ {
			var r1 = strings.NewReader(str)
			var v1 interface{}
			dc := NewStreamDecoder(r1)
			for dc.More() {
				e := dc.Decode(&v1)
				if e != nil {
					b.Fatal(e)
				}
			}
		}
	})
}

func TestStreamUnexpectedCloser(t *testing.T) {
	cases := []struct {
		input  string
		offset int64
		buf    string
	}{
		{"]", 0, "]"},
		{" \n}", 2, "}"},
		{"]tail", 0, "]tail"},
		{" \n}" + strings.Repeat("x", 16), 2, "}" + strings.Repeat("x", 16)},
	}
	for _, tc := range cases {
		// Explicit More() followed by Decode() commits leading whitespace.
		d := NewStreamDecoder(strings.NewReader(tc.input))
		require.False(t, d.More())
		require.Equal(t, tc.offset, d.InputOffset())
		b, err := ioutil.ReadAll(d.Buffered())
		require.NoError(t, err)
		require.Equal(t, tc.buf, string(b))

		var v interface{}
		err = d.Decode(&v)
		require.IsType(t, SyntaxError{}, err)
		require.Equal(t, tc.offset, d.InputOffset())
		b, rerr := ioutil.ReadAll(d.Buffered())
		require.NoError(t, rerr)
		require.Equal(t, tc.buf, string(b))

		require.False(t, d.More())
		require.Equal(t, err, d.Decode(&v))
		require.Equal(t, tc.offset, d.InputOffset())
		b, rerr = ioutil.ReadAll(d.Buffered())
		require.NoError(t, rerr)
		require.Equal(t, tc.buf, string(b))

		// Direct Decode() without More() preserves leading whitespace and offset 0.
		d2 := NewStreamDecoder(strings.NewReader(tc.input))
		err2 := d2.Decode(&v)
		require.IsType(t, SyntaxError{}, err2)
		require.Equal(t, int64(0), d2.InputOffset())
		b2, rerr := ioutil.ReadAll(d2.Buffered())
		require.NoError(t, rerr)
		require.Equal(t, tc.input, string(b2))
	}
}

func TestStreamChunkedErrors(t *testing.T) {
	t.Run("chunked_syntax_error", func(t *testing.T) {
		d := NewStreamDecoder(io.MultiReader(strings.NewReader(`{"x":`), strings.NewReader(`}`)))
		var v interface{}
		err := d.Decode(&v)
		require.Error(t, err)
		require.Equal(t, int64(0), d.InputOffset())
		b, rerr := ioutil.ReadAll(d.Buffered())
		require.NoError(t, rerr)
		require.Equal(t, `{"x":}`, string(b))
	})
	t.Run("truncated_eof", func(t *testing.T) {
		d := NewStreamDecoder(strings.NewReader(`{"x":`))
		var v interface{}
		require.Equal(t, io.ErrUnexpectedEOF, d.Decode(&v))
		require.Equal(t, int64(0), d.InputOffset())
		b, rerr := ioutil.ReadAll(d.Buffered())
		require.NoError(t, rerr)
		require.Equal(t, `{"x":`, string(b))
	})
	t.Run("reader_error", func(t *testing.T) {
		boom := io.ErrClosedPipe
		d := NewStreamDecoder(io.MultiReader(strings.NewReader(`{"x":`), errReader{err: boom}))
		var v interface{}
		require.Equal(t, boom, d.Decode(&v))
		require.Equal(t, int64(0), d.InputOffset())
		b, rerr := ioutil.ReadAll(d.Buffered())
		require.NoError(t, rerr)
		require.Equal(t, `{"x":`, string(b))
	})
}

type errReader struct {
	err error
}

func (e errReader) Read([]byte) (int, error) {
	return 0, e.err
}

func TestStreamTrailingWhitespaceEOF(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
		want   string
	}{
		{"short", []string{"{}  "}, "  "},
		{"chunked", []string{"{} ", " "}, "  "},
		{"long", []string{"{}" + strings.Repeat(" ", 16)}, strings.Repeat(" ", 16)},
		{"long_chunked", []string{"{}   ", "     ", "  \t\n"}, "          \t\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			readers := make([]io.Reader, len(tc.chunks))
			for i, c := range tc.chunks {
				readers[i] = strings.NewReader(c)
			}
			d := NewStreamDecoder(io.MultiReader(readers...))
			var v interface{}
			require.NoError(t, d.Decode(&v))
			require.Equal(t, int64(2), d.InputOffset())

			require.False(t, d.More())
			require.Equal(t, int64(2), d.InputOffset())
			b, err := ioutil.ReadAll(d.Buffered())
			require.NoError(t, err)
			require.Equal(t, tc.want, string(b))

			require.Equal(t, io.EOF, d.Decode(&v))
			require.Equal(t, int64(2), d.InputOffset())
			b, err = ioutil.ReadAll(d.Buffered())
			require.NoError(t, err)
			require.Equal(t, tc.want, string(b))
		})
	}
}

func TestStreamUnreadWhitespace(t *testing.T) {
	for _, tail := range []string{"  tail", " \t\r\n", "  []"} {
		d := NewStreamDecoder(strings.NewReader("{}" + tail))
		var v interface{}
		require.NoError(t, d.Decode(&v))
		b, err := ioutil.ReadAll(d.Buffered())
		require.NoError(t, err)
		require.Equal(t, tail, string(b))
		require.Equal(t, int64(2), d.InputOffset())
		if tail == "  []" {
			require.NoError(t, d.Decode(&v))
			require.Equal(t, int64(6), d.InputOffset())
		}
	}
}

func TestBufferedSpaceAcrossReads(t *testing.T) {
	for _, tail := range []string{"\n", " \t\r\n   ", "        ", strings.Repeat(" \t", 100)} {
		r := io.MultiReader(strings.NewReader("{}"+tail), strings.NewReader("[]"))
		d := NewStreamDecoder(r)
		var v interface{}
		require.NoError(t, d.Decode(&v))
		saved := d.Buffered()
		require.Equal(t, int64(2), d.InputOffset())
		require.True(t, d.More())
		b, err := ioutil.ReadAll(saved)
		require.NoError(t, err)
		require.Equal(t, tail, string(b))
		require.Equal(t, int64(2+len(tail)), d.InputOffset())
		require.NoError(t, d.Decode(&v))
		require.Equal(t, int64(4+len(tail)), d.InputOffset())
		require.Equal(t, io.EOF, d.Decode(&v))
	}

	// Exercise restoring a detached tail larger than the maximum pooled buffer
	// without double-reallocating beyond 2*len(tail).
	bigTail := strings.Repeat(" ", int(option.LimitBufferSize)+1024)
	d := NewStreamDecoder(strings.NewReader("[]"))
	d.buf = []byte(bigTail)
	d.detached = true
	require.NoError(t, d.refill())
	require.False(t, d.detached)
	require.Equal(t, 2*len(bigTail), cap(d.buf))
	require.Equal(t, bigTail+"[]", string(d.buf))
}

func TestStreamNumberAcrossBufferBoundary(t *testing.T) {
	// Reproduces M5: after detaching 4094 spaces from a 4096-byte buffer,
	// refilling leaves a number split across the read boundary.
	input := "{}" + strings.Repeat(" ", 6140) + "123"
	d := NewStreamDecoder(strings.NewReader(input))
	var v interface{}
	require.NoError(t, d.Decode(&v))
	require.NoError(t, d.Decode(&v))
	require.Equal(t, float64(123), v)
	require.Equal(t, io.EOF, d.Decode(&v))

	// Chunked number split across reads.
	d2 := NewStreamDecoder(io.MultiReader(strings.NewReader("1"), strings.NewReader("23"), strings.NewReader(" 45")))
	require.NoError(t, d2.Decode(&v))
	require.Equal(t, float64(123), v)
	b, err := ioutil.ReadAll(d2.Buffered())
	require.NoError(t, err)
	require.Equal(t, " 45", string(b))
	require.NoError(t, d2.Decode(&v))
	require.Equal(t, float64(45), v)
	require.Equal(t, io.EOF, d2.Decode(&v))

	// Consecutive top-level values without whitespace (M6) and long whitespace (M2).
	for _, tc := range []struct {
		name   string
		reader io.Reader
		want2  interface{}
	}{
		{"num_then_bool", io.MultiReader(strings.NewReader("1"), strings.NewReader("true ")), true},
		{"num_then_obj", io.MultiReader(strings.NewReader("1"), strings.NewReader("{}")), map[string]interface{}{}},
		{"num_then_neg", io.MultiReader(strings.NewReader("1"), strings.NewReader("-2")), float64(-2)},
		{"num_long_space_num", strings.NewReader("1" + strings.Repeat(" ", 16) + "2"), float64(2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dec := NewStreamDecoder(tc.reader)
			var first, second interface{}
			require.NoError(t, dec.Decode(&first))
			require.Equal(t, float64(1), first)
			require.Equal(t, int64(1), dec.InputOffset())
			require.NoError(t, dec.Decode(&second))
			require.Equal(t, tc.want2, second)
		})
	}

	// Leading-zero adjacent numbers must not drop the second value (single and chunked).
	for _, tc := range []struct {
		name   string
		reader io.Reader
		want1  float64
		off1   int64
		buf1   string
		want2  float64
		off2   int64
		buf2   string
	}{
		{"0_then_1_chunked", io.MultiReader(strings.NewReader("0"), strings.NewReader("1 ")), 0, 1, "1 ", 1, 2, " "},
		{"0_then_1_single", strings.NewReader("01 "), 0, 1, "1 ", 1, 2, " "},
		{"neg0_then_2_chunked", io.MultiReader(strings.NewReader("-0"), strings.NewReader("2 ")), 0, 2, "2 ", 2, 3, " "},
		{"neg0_then_2_single", strings.NewReader("-02 "), 0, 2, "2 ", 2, 3, " "},
		{"0_then_12.3_chunked", io.MultiReader(strings.NewReader("0"), strings.NewReader("12.3 ")), 0, 1, "12.3 ", 12.3, 5, " "},
		{"0_then_12.3_single", strings.NewReader("012.3 "), 0, 1, "12.3 ", 12.3, 5, " "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dec := NewStreamDecoder(tc.reader)
			var first, second interface{}
			require.NoError(t, dec.Decode(&first))
			require.Equal(t, tc.want1, first)
			require.Equal(t, tc.off1, dec.InputOffset())
			b, err := ioutil.ReadAll(dec.Buffered())
			require.NoError(t, err)
			require.Equal(t, tc.buf1, string(b))
			require.NoError(t, dec.Decode(&second))
			require.Equal(t, tc.want2, second)
			require.Equal(t, tc.off2, dec.InputOffset())
			b, err = ioutil.ReadAll(dec.Buffered())
			require.NoError(t, err)
			require.Equal(t, tc.buf2, string(b))
		})
	}

	// Data returned together with a non-EOF error (M7): complete value succeeds,
	// subsequent Decode reports the error.
	t.Run("data_with_non_eof_err", func(t *testing.T) {
		boom := io.ErrClosedPipe
		dec := NewStreamDecoder(&seqReader{
			steps: []readStep{
				{data: "1", err: nil},
				{data: "23 ", err: boom},
			},
		})
		var v interface{}
		require.NoError(t, dec.Decode(&v))
		require.Equal(t, float64(123), v)
		require.Equal(t, int64(3), dec.InputOffset())
		b, err := ioutil.ReadAll(dec.Buffered())
		require.NoError(t, err)
		require.Equal(t, " ", string(b))
		require.Equal(t, boom, dec.Decode(&v))
	})
}

type readStep struct {
	data string
	err  error
}

type seqReader struct {
	steps []readStep
	idx   int
}

func (r *seqReader) Read(p []byte) (int, error) {
	if r.idx >= len(r.steps) {
		return 0, io.EOF
	}
	st := r.steps[r.idx]
	r.idx++
	n := copy(p, st.data)
	return n, st.err
}

func TestStreamSkipNonEOFSyntaxError(t *testing.T) {
	// Invalid leading bytes (including NUL) must fail immediately with SyntaxError
	// without calling Read again and while preserving Buffered.
	for _, input := range []string{"x", "\x00", " \x00"} {
		d := NewStreamDecoder(io.MultiReader(strings.NewReader(input), errReader{err: io.ErrClosedPipe}))
		var v interface{}
		err := d.Decode(&v)
		require.IsType(t, SyntaxError{}, err)
		require.Equal(t, int64(0), d.InputOffset())
		b, rerr := ioutil.ReadAll(d.Buffered())
		require.NoError(t, rerr)
		require.Equal(t, input, string(b))
	}
}

type zeroReader struct{}

func (zeroReader) Read([]byte) (int, error) { return 0, nil }

type emptyThenDataReader struct {
	chunks       []string
	emptyPerRead int
	emptiesLeft  int
	idx          int
}

func (r *emptyThenDataReader) Read(p []byte) (int, error) {
	if r.idx >= len(r.chunks) {
		return 0, io.EOF
	}
	if r.emptiesLeft > 0 {
		r.emptiesLeft--
		return 0, nil
	}
	n := copy(p, r.chunks[r.idx])
	r.idx++
	r.emptiesLeft = r.emptyPerRead
	return n, nil
}

func TestStreamNoProgressReader(t *testing.T) {
	var v interface{}
	d := NewStreamDecoder(zeroReader{})
	require.Equal(t, io.ErrNoProgress, d.Decode(&v))

	d2 := NewStreamDecoder(io.MultiReader(strings.NewReader("1"), zeroReader{}))
	require.Equal(t, io.ErrNoProgress, d2.Decode(&v))

	d3 := NewStreamDecoder(io.MultiReader(strings.NewReader(`{"a":`), zeroReader{}))
	require.Equal(t, io.ErrNoProgress, d3.Decode(&v))

	// 99 consecutive empty reads before each chunk must succeed and reset the counter.
	flaky := &emptyThenDataReader{
		chunks:       []string{`{"a":`, `1} `, `2`},
		emptyPerRead: maxConsecutiveEmptyReads - 1,
		emptiesLeft:  maxConsecutiveEmptyReads - 1,
	}
	d4 := NewStreamDecoder(flaky)
	require.NoError(t, d4.Decode(&v))
	require.Equal(t, map[string]interface{}{"a": float64(1)}, v)
	require.NoError(t, d4.Decode(&v))
	require.Equal(t, float64(2), v)
	require.Equal(t, io.EOF, d4.Decode(&v))

	// 100 consecutive empty reads must fail with io.ErrNoProgress.
	stalled := &emptyThenDataReader{
		chunks:       []string{`{}`},
		emptyPerRead: maxConsecutiveEmptyReads,
		emptiesLeft:  maxConsecutiveEmptyReads,
	}
	d5 := NewStreamDecoder(stalled)
	require.Equal(t, io.ErrNoProgress, d5.Decode(&v))
}

func BenchmarkStreamWhitespace(b *testing.B) {
	for _, tc := range []struct{ name, tail string }{
		{"None", ""}, {"Newline", "\n"}, {"Mixed", "  \n"}, {"Long", strings.Repeat(" ", 32)},
	} {
		input := `{"ID":1}` + tc.tail
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				d := NewStreamDecoder(strings.NewReader(input))
				var v struct{ ID int }
				if err := d.Decode(&v); err != nil || v.ID != 1 {
					b.Fatal(err)
				}
			}
		})
	}
}
