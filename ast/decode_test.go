/*
 * Copyright 2022 ByteDance Inc.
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
	"testing"
	"unicode/utf8"

	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/rt"
)

func Test_DecodeString(t *testing.T) {
	type args struct {
		src      string
		pos      int
		needEsc  bool
		validStr bool
	}
	invalidstr := rt.Mem2Str([]byte{'"', 193, 255, '"'})
	println(utf8.ValidString(invalidstr))

	tests := []struct {
		name       string
		args       args
		wantV      string
		wantRet    int
		wantHasEsc bool
	}{
		{"empty", args{`""`, 0, false, false}, "", 2, false},
		{"one", args{`"1"`, 0, false, false}, "1", 3, false},
		{"escape", args{`"\\"`, 0, false, false}, `\\`, 4, true},
		{"escape", args{`"\\"`, 0, true, true}, `\`, 4, true},
		{"uft8", args{`"\u263a"`, 0, false, false}, `\u263a`, 8, true},
		{"uft8", args{`"\u263a"`, 0, true, true}, `☺`, 8, true},
		{"invalid uft8", args{`"\xx"`, 0, false, false}, `\xx`, 5, true},
		{"invalid escape", args{`"\xx"`, 0, false, true}, `\xx`, 5, true},
		{"invalid escape", args{`"\xx"`, 0, true, true}, ``, -3, true},
		{"invalid string", args{invalidstr, 0, false, false}, invalidstr[1:3], 4, false},
		{"invalid string", args{invalidstr, 0, true, true}, "", -10, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotV, gotRet, gotHasEsc := _DecodeString(tt.args.src, tt.args.pos, tt.args.needEsc, tt.args.validStr)
			if gotV != tt.wantV {
				t.Errorf("_DecodeString() gotV = %v, want %v", gotV, tt.wantV)
			}
			if gotRet != tt.wantRet {
				t.Errorf("_DecodeString() gotRet = %v, want %v", gotRet, tt.wantRet)
			}
			if gotHasEsc != tt.wantHasEsc {
				t.Errorf("_DecodeString() gotHasEsc = %v, want %v", gotHasEsc, tt.wantHasEsc)
			}
		})
	}
}

func TestFallbackScanners(t *testing.T) {
	const (
		eof     = -int(types.ERR_EOF)
		invalid = -int(types.ERR_INVALID_CHAR)
		badNum  = -int(types.ERR_INVALID_NUMBER_FMT)
	)
	integer := func(src string, pos int) int { ret, _, _ := decodeInt64(src, pos); return ret }
	float := func(src string, pos int) int { ret, _, _ := decodeFloat64(src, pos); return ret }
	str := func(src string, pos int) int { ret, _ := skipString(src, pos); return ret }
	object := func(src string, pos int) int { return skipPair(src, pos, '{', '}') }

	tests := []struct {
		name string
		scan func(src string, pos int) int
		src  string
		pos  int
		want int
	}{
		{"blank", skipBlank, "", 0, eof},
		{"blank", skipBlank, " \t\r\n", 0, eof},
		{"blank", skipBlank, " \t\r\nx", 0, 4},
		{"blank", skipBlank, "x ", 1, eof},
		{"blank", skipBlank, "x", 1, eof},
		{"blank", skipBlank, "x", 2, eof},

		{"number", skipNumber, "", 0, eof},
		{"number", skipNumber, "-", 0, eof},
		{"number", skipNumber, "1", 0, 1},
		{"number", skipNumber, "-1,", 0, 2},
		{"number", skipNumber, "1.", 0, eof},
		{"number", skipNumber, "1.5", 0, 3},
		{"number", skipNumber, ".5", 0, invalid},
		{"number", skipNumber, "1e", 0, eof},
		{"number", skipNumber, "1e+", 0, eof},
		{"number", skipNumber, "1e+5", 0, 4},
		{"number", skipNumber, "1-", 0, invalid},
		{"number", skipNumber, "-x", 0, invalid},
		{"number", skipNumber, "01", 0, 2},
		{"number", skipNumber, "1e,", 0, 2},
		{"number", skipNumber, "1", 1, eof},
		{"number", skipNumber, "1", 2, eof},

		{"int64", integer, "", 0, eof},
		{"int64", integer, "-", 0, eof},
		{"int64", integer, "-x", 0, invalid},
		{"int64", integer, "x-12", 1, 4},
		{"int64", integer, "12]", 0, 2},
		{"int64", integer, "12.", 0, badNum},
		{"int64", integer, "12e", 0, badNum},
		{"int64", integer, "9223372036854775808", 0, 19},
		{"int64", integer, "1", 1, eof},
		{"int64", integer, "1", 2, eof},

		{"float64", float, "", 0, eof},
		{"float64", float, "-", 0, eof},
		{"float64", float, "-x", 0, invalid},
		{"float64", float, "x-1.5e3", 1, 7},
		{"float64", float, "1.5]", 0, 3},
		{"float64", float, "1e", 0, invalid},
		{"float64", float, "1e999", 0, 5},
		{"float64", float, "1", 1, eof},
		{"float64", float, "1", 2, eof},

		{"string", str, "", 0, eof},
		{"string", str, `"`, 0, eof},
		{"string", str, `""`, 0, 2},
		{"string", str, `"a`, 0, eof},
		{"string", str, `"\`, 0, eof},
		{"string", str, `"\"`, 0, eof},
		{"string", str, `"\""`, 0, 4},
		{"string", str, `xy`, 0, invalid},
		{"string", str, `""`, 1, eof},
		{"string", str, `""`, 2, eof},
		{"string", str, `""`, 3, eof},

		{"pair", object, "", 0, eof},
		{"pair", object, "{", 0, eof},
		{"pair", object, "{}", 0, 2},
		{"pair", object, "{{}", 0, invalid},
		{"pair", object, `{"}"}`, 0, 5},
		{"pair", object, `{"\"}"}`, 0, 7},
		{"pair", object, `{\`, 0, invalid},
		{"pair", object, `{"\`, 0, invalid},
		{"pair", object, "[]", 0, invalid},
		{"pair", object, "{}", 1, eof},
		{"pair", object, "{}", 2, eof},
		{"pair", object, "{}", 3, eof},
	}
	for _, tt := range tests {
		if got := tt.scan(tt.src, tt.pos); got != tt.want {
			t.Errorf("%s(%q, %d) = %d, want %d", tt.name, tt.src, tt.pos, got, tt.want)
		}
	}
}

func TestFallbackScannersStayInBounds(t *testing.T) {
	// Cut each document at every length. The bytes behind the cut would change
	// the result if a scanner looked at them.
	docs := []string{
		"  \t\r\n  1",
		"-1234.5678e+10 ",
		"-9223372036854775808 ",
		`"a\\\"\u263a b" `,
		`{"a":{"}":["\\\"",{}]},"b":-1.5e-3} `,
		`[[1,2],["]","\\"],{"a":[]}] `,
	}
	type result struct {
		blank, number, integer, float, str, ep, object, array int
		iv                                                    int64
		fv                                                    float64
	}
	scan := func(src string, pos int) (r result) {
		r.blank = skipBlank(src, pos)
		r.number = skipNumber(src, pos)
		r.integer, r.iv, _ = decodeInt64(src, pos)
		r.float, r.fv, _ = decodeFloat64(src, pos)
		r.str, r.ep = skipString(src, pos)
		r.object = skipPair(src, pos, '{', '}')
		r.array = skipPair(src, pos, '[', ']')
		return r
	}
	for _, doc := range docs {
		for n := 0; n <= len(doc); n++ {
			cut := doc[:n]
			alone := string([]byte(cut))
			for pos := 0; pos <= n+1; pos++ {
				if got, want := scan(cut, pos), scan(alone, pos); got != want {
					t.Fatalf("scan(%q, %d) = %+v, want %+v", cut, pos, got, want)
				}
				if got := scan(cut, pos); got.blank > n || got.number > n || got.integer > n ||
					got.float > n || got.str > n || got.object > n || got.array > n {
					t.Fatalf("scan(%q, %d) = %+v, past the end", cut, pos, got)
				}
			}
		}
	}
}
