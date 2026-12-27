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

package issue_test

import (
	"testing"

	"github.com/bytedance/sonic"
)

func TestIssue1044_NullElement(t *testing.T) {
	for _, cas := range []unmTestCase{
		{name: "string list", data: []byte(`["a",null]`), newfn: func() interface{} { return new([]string) }},
		{name: "int list", data: []byte(`[1,null]`), newfn: func() interface{} { return new([]int) }},
		{name: "byte list", data: []byte(`[1,null]`), newfn: func() interface{} { return new([]byte) }},
		{name: "string map", data: []byte(`{"phone":null}`), newfn: func() interface{} { return new(map[string]string) }},
	} {
		t.Run(cas.name, func(t *testing.T) {
			assertUnmarshal(t, sonic.ConfigDefault, cas)
			assertUnmarshal(t, sonic.ConfigStd, cas)
		})
	}
}
