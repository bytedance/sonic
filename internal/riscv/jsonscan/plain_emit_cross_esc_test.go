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

package jsonscan

import (
	"bytes"
	"strings"
	"testing"
)

func TestPlainEmitCrossBlockEscapedStringParity(t *testing.T) {
	pad48 := strings.Repeat("a", 48)
	cases := []struct {
		name string
		src  string
	}{
		{"valid_slashes_val", `{"k":"` + pad48 + `https:\/\/example.com\/a\/b\/c.png"}`},
		{"valid_escapes_val", `{"k":"` + pad48 + `x\"y\\z\n\t\u4e2d\uD83D\uDE00"}`},
		{"valid_slashes_key", `{"` + pad48 + `key\/sub\/name":"v\/1"}`},
		{"valid_root_string", `"` + pad48 + `root\/escaped\/string"`},
		{"valid_multi_urls", `{"a":"` + pad48 + `https:\/\/a.test\/1","b":"` + pad48 + `https:\/\/b.test\/2"}`},
		{"invalid_escape_x", `{"k":"` + pad48 + `https:\/\/ok\xbad"}`},
		{"invalid_unicode_short", `{"k":"` + pad48 + `https:\/\/ok\u12"}`},
		{"invalid_unicode_hex", `{"k":"` + pad48 + `https:\/\/ok\u123g"}`},
		{"lone_surrogate", `{"k":"` + pad48 + `https:\/\/ok\uD800end"}`},
		{"control_after_escape", "{\"k\":\"" + pad48 + `https:\/\/ok` + "\x01end\"}"},
		{"control_before_escape", "{\"k\":\"" + pad48 + "ab\x01" + `https:\/\/ok"}`},
	}

	profiles := []struct {
		name string
		prof Profile
	}{
		{"default", StrictProfile(false, false, false, false, false, true)},
		{"use_number", StrictProfile(false, false, false, true, false, true)},
		{"strict", StrictProfile(true, true, true, false, false, true)},
	}

	for _, pr := range profiles {
		for _, tc := range cases {
			t.Run(pr.name+"/"+tc.name, func(t *testing.T) {
				var mFast, mRef Machine
				mFast.Nodes = make([]Node, 256)
				mFast.Reset(pr.prof, ModeEmit)
				resFast := mFast.Step(tc.src, true)

				mRef.Nodes = make([]Node, 256)
				mRef.Reset(pr.prof, ModeEmit)
				mRef.SetBatchCapForTest(0)
				resRef := mRef.Step(tc.src, true)

				if resFast.Reason != resRef.Reason ||
					resFast.Code != resRef.Code ||
					resFast.ErrorOffset != resRef.ErrorOffset ||
					resFast.Consumed != resRef.Consumed ||
					resFast.Produced != resRef.Produced {
					t.Fatalf("ScanResult mismatch:\n  fast=%+v\n  ref =%+v", resFast, resRef)
				}
				if resFast.Reason == StopDone {
					if mFast.NodeLen != mRef.NodeLen {
						t.Fatalf("NodeLen mismatch: fast=%d ref=%d", mFast.NodeLen, mRef.NodeLen)
					}
					for i := 0; i < mFast.NodeLen; i++ {
						if mFast.Nodes[i] != mRef.Nodes[i] {
							t.Fatalf("Node[%d] mismatch: fast=%+v ref=%+v", i, mFast.Nodes[i], mRef.Nodes[i])
						}
					}
					if !bytes.Equal(mFast.Unesc, mRef.Unesc) {
						t.Fatalf("Unesc mismatch: fast=%q ref=%q", mFast.Unesc, mRef.Unesc)
					}
				}
			})
		}
	}
}
