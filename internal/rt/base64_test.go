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

package rt

import (
	"bytes"
	"strings"
	"testing"
)

func TestDecodeBase64ShortPaddedTailBounds(t *testing.T) {
	cases := []struct {
		raw  string
		want []byte // expected bytes on legacy base64x v0.1.6 if accepted
	}{
		{"AB=", []byte{0x00}},
		{"QUJD/w=", []byte{'A', 'B', 'C', 0xff}},
		{"QUJD/w=\n", []byte{'A', 'B', 'C', 0xff}},
		{"QQ=\n", []byte{'A'}},
		{strings.Repeat("QUJD", 16) + "/w=", append(bytes.Repeat([]byte("ABC"), 16), 0xff)},     // 67 chars
		{strings.Repeat("QUJD", 8192) + "/w=", append(bytes.Repeat([]byte("ABC"), 8192), 0xff)}, // 32771 chars
	}
	for _, tc := range cases {
		ret, err := DecodeBase64([]byte(tc.raw))
		if err != nil {
			if ret != nil {
				t.Fatalf("DecodeBase64(%q): expected nil slice on error, got len=%d", tc.raw, len(ret))
			}
			continue
		}
		if len(ret) > cap(ret) {
			t.Fatalf("DecodeBase64(%q): len(%d) > cap(%d)", tc.raw, len(ret), cap(ret))
		}
		if !bytes.Equal(ret, tc.want) {
			t.Fatalf("DecodeBase64(%q): decoded bytes mismatch: got len=%d, want len=%d", tc.raw, len(ret), len(tc.want))
		}
	}

	for _, invalid := range []string{"!!!!", "QUJ!", "====="} {
		ret, err := DecodeBase64([]byte(invalid))
		if err == nil {
			t.Fatalf("DecodeBase64(%q): expected error, got %q", invalid, ret)
		}
		if ret != nil {
			t.Fatalf("DecodeBase64(%q): expected nil slice on error, got len=%d", invalid, len(ret))
		}
	}
}

func TestDecodeBase64ValidInputs(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"QQ==", "A"},
		{"QUI=", "AB"},
		{"QUJD", "ABC"},
		{"QUJDQQ==", "ABCA"},
		{"QUJDREU=", "ABCDE"},
	}
	for _, tc := range cases {
		ret, err := DecodeBase64([]byte(tc.in))
		if err != nil {
			t.Fatalf("DecodeBase64(%q) unexpected error: %v", tc.in, err)
		}
		if string(ret) != tc.want {
			t.Fatalf("DecodeBase64(%q) = %q, want %q", tc.in, ret, tc.want)
		}
		if len(ret) > cap(ret) {
			t.Fatalf("DecodeBase64(%q): len(%d) > cap(%d)", tc.in, len(ret), cap(ret))
		}
	}
}
