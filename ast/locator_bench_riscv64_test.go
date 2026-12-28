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

package ast

import (
	"strings"
	"testing"
)

var benchGetManySink []Node

func BenchmarkGetManyWithPlanValidateTargets(b *testing.B) {
	longStr := strings.Repeat("x", 32<<10)
	cases := []struct {
		name  string
		doc   string
		paths [][]interface{}
	}{
		{
			name:  "LongStr32KiB_ak_and_b",
			doc:   `{"a":{"k":{"s":"` + longStr + `"}},"b":{"v":1}}`,
			paths: [][]interface{}{{"a", "k"}, {"b"}},
		},
		{
			name:  "LongStr32KiB_a_and_an",
			doc:   `{"a":{"n":42,"s":"` + longStr + `"},"b":{"v":1}}`,
			paths: [][]interface{}{{"a"}, {"a", "n"}},
		},
		{
			name:  "SmallObj_ak_and_b",
			doc:   `{"a":{"k":{"s":"hello","n":1}},"b":{"v":2}}`,
			paths: [][]interface{}{{"a", "k"}, {"b"}},
		},
	}

	for _, tc := range cases {
		plan, err := CompilePathPlan(tc.paths...)
		if err != nil {
			b.Fatalf("%s: CompilePathPlan: %v", tc.name, err)
		}
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				nodes, err := NewSearcher(tc.doc).GetManyWithPlan(plan)
				if err != nil {
					b.Fatal(err)
				}
				benchGetManySink = nodes
			}
		})
	}
}
