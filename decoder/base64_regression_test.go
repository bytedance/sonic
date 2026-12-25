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

package decoder_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
)

func TestDecodeBase64ShortPaddedTailNoOverflow(t *testing.T) {
	type payload struct {
		J []byte `json:"j"`
	}

	cases := []struct {
		name string
		raw  string
		want []byte // expected decoded bytes on legacy base64x v0.1.6 if accepted
	}{
		{"3chars", "AB=", []byte{0x00}},
		{"7chars", "QUJD/w=", []byte{'A', 'B', 'C', 0xff}},
		{"7chars_newline", `QUJD/w=\n`, []byte{'A', 'B', 'C', 0xff}},
		{"67chars", strings.Repeat("QUJD", 16) + "/w=", append(bytes.Repeat([]byte("ABC"), 16), 0xff)},
		{"32771chars", strings.Repeat("QUJD", 8192) + "/w=", append(bytes.Repeat([]byte("ABC"), 8192), 0xff)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := fmt.Sprintf(`{"j":"%s"}`, tc.raw)
			var p payload
			err := sonic.Unmarshal([]byte(input), &p)
			if len(p.J) > cap(p.J) {
				t.Fatalf("input %s: returned slice len(%d) > cap(%d) (err=%v)", tc.name, len(p.J), cap(p.J), err)
			}
			if err != nil {
				if len(p.J) != 0 {
					t.Fatalf("input %s: error return left non-empty slice len=%d", tc.name, len(p.J))
				}
				return
			}
			if !bytes.Equal(p.J, tc.want) {
				t.Fatalf("input %s: decoded bytes mismatch: got len=%d, want len=%d", tc.name, len(p.J), len(tc.want))
			}
		})
	}

	t.Run("invalid_chars_rejected", func(t *testing.T) {
		for _, raw := range []string{"!!!!", "QUJ!", "====="} {
			var p payload
			err := sonic.Unmarshal([]byte(fmt.Sprintf(`{"j":"%s"}`, raw)), &p)
			if err == nil {
				t.Fatalf("Unmarshal(%q): expected error, got %q", raw, p.J)
			}
			if len(p.J) != 0 || len(p.J) > cap(p.J) {
				t.Fatalf("Unmarshal(%q): invalid slice state on error len=%d cap=%d", raw, len(p.J), cap(p.J))
			}
		}
	})
}

func TestDecodeBase64ValidSlices(t *testing.T) {
	type payload struct {
		J []byte `json:"j"`
	}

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
		input := fmt.Sprintf(`{"j":"%s"}`, tc.in)
		var p payload
		if err := sonic.Unmarshal([]byte(input), &p); err != nil {
			t.Fatalf("Unmarshal(%q) unexpected error: %v", tc.in, err)
		}
		if string(p.J) != tc.want {
			t.Fatalf("Unmarshal(%q) = %q, want %q", tc.in, p.J, tc.want)
		}
		if len(p.J) > cap(p.J) {
			t.Fatalf("Unmarshal(%q): len(%d) > cap(%d)", tc.in, len(p.J), cap(p.J))
		}
	}
}
