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

package alg

// These tests pin Quote()'s correctness across the scalar noEscapeNeeded fast
// path threshold (len(val) < 16): short clean strings take the fast path,
// longer or escaped strings take the native.Quote path — all must match
// encoding/json's output byte for byte.

import (
	"encoding/json"
	"strings"
	"testing"
)

func stdQuote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestQuoteFastPathBoundary(t *testing.T) {
	// clean ASCII at every length around the 16-byte threshold
	for n := 0; n <= 40; n++ {
		val := strings.Repeat("a", n)
		if got := string(Quote(nil, val, false)); got != stdQuote(val) {
			t.Fatalf("len=%d: Quote() = %q, want %q", n, got, stdQuote(val))
		}
	}
	// escaped characters at every length around the threshold (native path)
	for n := 0; n <= 40; n++ {
		val := strings.Repeat("a", n) + "\"\\\n"
		if got := string(Quote(nil, val, false)); got != stdQuote(val) {
			t.Fatalf("len=%d escaped: Quote() = %q, want %q", n, got, stdQuote(val))
		}
	}
}

func TestQuoteFastPathContent(t *testing.T) {
	vals := []string{
		"",
		"a",
		"key_name",
		"0123456789abcde",  // 15 bytes: fast path
		"0123456789abcdef", // 16 bytes: native path
		"0123456789abcdefg",
		"hello, world!",
		"a\"b",
		"a\\b",
		"line1\nline2\tend",
		string([]byte{0, 1, 0x1f, 'a'}),
		strings.Repeat("x", 1024),
		strings.Repeat("y\x01", 512),
	}
	for _, val := range vals {
		if got := string(Quote(nil, val, false)); got != stdQuote(val) {
			t.Fatalf("Quote(%q) = %q, want %q", val, got, stdQuote(val))
		}
	}
}

func TestQuoteDouble(t *testing.T) {
	// double mode: the output's json value is the *quoted* form of val
	// (`"..."`), and the scalar fast path never applies (it requires
	// !double). Only pin the stable, fast-path-independent cases here.
	out := string(Quote(nil, "abc", true))
	if out != stdQuote(`"abc"`) {
		t.Fatalf("Quote(double, \"abc\") = %q, want %q", out, stdQuote(`"abc"`))
	}
	out = string(Quote(nil, "", true))
	var back string
	if err := json.Unmarshal([]byte(out), &back); err != nil {
		t.Fatalf("Quote(double) output %q is not valid json: %v", out, err)
	}
}
