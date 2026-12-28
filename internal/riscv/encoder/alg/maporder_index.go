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

package alg

// Sort indices to avoid pointer write barriers and keep pair storage fixed.
type platformMapOrder struct{ order []int }

func (p *MapIterator) sortMapPairs() {
	n := len(p.kvs)
	if cap(p.order) < n {
		p.order = make([]int, n)
	} else {
		p.order = p.order[:n]
	}
	for i := range p.order {
		p.order[i] = i
	}
	radixSortMapOrder(p.order, p.data(), 0, maxDepth(n))
}

func (p *MapIterator) orderedMapPair(i int) *_MapPair { return p.at(p.order[i]) }
