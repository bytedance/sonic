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
	}{
		{"3chars", "AB="},
		{"7chars", "QUJD/w="},
		{"7chars_newline", `QUJD/w=\n`},
		{"67chars", strings.Repeat("QUJD", 16) + "/w="},
		{"32771chars", strings.Repeat("QUJD", 8192) + "/w="},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := fmt.Sprintf(`{"j":"%s"}`, tc.raw)
			var p payload
			err := sonic.Unmarshal([]byte(input), &p)
			if len(p.J) > cap(p.J) {
				t.Fatalf("input %s: returned slice len(%d) > cap(%d) (err=%v)", tc.name, len(p.J), cap(p.J), err)
			}
			// Read all decoded bytes via a non-trivial reduction to ensure no OOB or corruption.
			if err == nil {
				var sum byte
				for _, b := range p.J {
					sum ^= b
				}
				_ = sum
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
