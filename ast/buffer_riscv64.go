//go:build riscv64 && go1.21

/**
 * Copyright 2023 ByteDance Inc.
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
	"sort"
	"sync/atomic"
	"unsafe"
)

type nodeChunk [_DEFAULT_NODE_CAP]Node

func insertTomb(tombs []int32, slot int32) []int32 {
	n := len(tombs)
	if n == 0 || slot > tombs[n-1] {
		return append(tombs, slot)
	}
	lo, hi := 0, n
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if tombs[mid] < slot {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < n && tombs[lo] == slot {
		return tombs
	}
	tombs = append(tombs, 0)
	copy(tombs[lo+1:], tombs[lo:])
	tombs[lo] = slot
	return tombs
}

func removeTomb(tombs []int32, slot int32) []int32 {
	n := len(tombs)
	if n == 0 || slot > tombs[n-1] || slot < tombs[0] {
		return tombs
	}
	lo, hi := 0, n
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if tombs[mid] < slot {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < n && tombs[lo] == slot {
		copy(tombs[lo:], tombs[lo+1:])
		return tombs[:n-1]
	}
	return tombs
}

// resolveLiveSlot maps liveIdx (0 <= liveIdx < size - len(tombs)) to its
// physical slot index using the strictly ascending tombstone slice in O(log k).
func resolveLiveSlot(tombs []int32, liveIdx int) int {
	k := len(tombs)
	if k <= 8 {
		slot := liveIdx
		for _, t := range tombs {
			if int(t) <= slot {
				slot++
			} else {
				break
			}
		}
		return slot
	}
	lo, hi := 0, k
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if int(tombs[mid])-mid <= liveIdx {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return liveIdx + lo
}

type nodesExtra struct {
	tail       []*nodeChunk
	tailBuf    [2]*nodeChunk
	tombs      []int32
	tombsEpoch uint64
	tombsInit  bool
}

func (ex *nodesExtra) growTailLength(l int) {
	if l <= len(ex.tail) {
		return
	}
	if ex.tail == nil && l <= len(ex.tailBuf) {
		ex.tail = ex.tailBuf[:l]
		return
	}
	c := cap(ex.tail)
	for c < l {
		c += 1 + c>>_APPEND_GROW_SHIFT
	}
	if c == cap(ex.tail) {
		ex.tail = ex.tail[:l]
		return
	}
	tmp := make([]*nodeChunk, l, c)
	copy(tmp, ex.tail)
	ex.tail = tmp
}

type linkedNodes struct {
	head  []Node
	extra *nodesExtra
	size  int
}

type defaultLinkedNodes struct {
	v       linkedNodes
	headBuf nodeChunk
}

func newDefaultLinkedNodes() *linkedNodes {
	s := new(defaultLinkedNodes)
	s.v.head = s.headBuf[:]
	return &s.v
}

func (self *linkedNodes) ensureExtra() *nodesExtra {
	if self.extra == nil {
		self.extra = new(nodesExtra)
	}
	return self.extra
}

func (self *linkedNodes) Cap() int {
	if self == nil {
		return 0
	}
	c := len(self.head)
	if c == 0 && self.extra == nil {
		return _DEFAULT_NODE_CAP
	}
	if self.extra != nil {
		c += len(self.extra.tail) * _DEFAULT_NODE_CAP
	}
	return c
}

func (self *linkedNodes) Len() int {
	if self == nil {
		return 0
	}
	return self.size
}

func (self *linkedNodes) At(i int) *Node {
	if self == nil || uint(i) >= uint(self.size) {
		return nil
	}
	if i < len(self.head) {
		return &self.head[i]
	}
	if self.extra != nil {
		off := i - len(self.head)
		a, b := off/_DEFAULT_NODE_CAP, off%_DEFAULT_NODE_CAP
		if a < len(self.extra.tail) {
			return &self.extra.tail[a][b]
		}
	}
	return nil
}

// NodeAtLive resolves the liveIdx-th existing element (0 <= liveIdx < liveCount)
// without moving chunked Node addresses. When no tombstones exist (size == liveCount),
// physical slot and live index coincide; otherwise unset slots are skipped.
func (self *linkedNodes) NodeAtLive(liveIdx int, liveCount int) (*Node, int) {
	if self == nil || liveIdx < 0 || liveIdx >= liveCount {
		return nil, -1
	}
	if self.size == liveCount {
		return self.At(liveIdx), liveIdx
	}
	if ex := self.extra; ex != nil && ex.tombsInit && len(ex.tombs) > 0 &&
		ex.tombsEpoch == atomic.LoadUint64(&astSyntaxErrEpoch) &&
		self.size-len(ex.tombs) == liveCount {
		slot := resolveLiveSlot(ex.tombs, liveIdx)
		if v := self.At(slot); v != nil && v.Exists() {
			return v, slot
		}
	}
	for slot := 0; slot < self.size; slot++ {
		v := self.At(slot)
		if v.Exists() {
			if liveIdx == 0 {
				return v, slot
			}
			liveIdx--
		}
	}
	return nil, -1
}

// visibleSlots bounds a bulk read by the receiver's logical length, even
// when a shallow copy shares tombstones or a subsequently appended tail.
func (self *linkedNodes) visibleSlots(liveCount int) int {
	if self == nil {
		return 0
	}
	if liveCount >= self.size {
		return self.size
	}
	return self.visiblePrefixSlots(liveCount)
}

func (self *linkedNodes) visiblePrefixSlots(liveCount int) int {
	if liveCount == 0 {
		return 0
	}
	if _, slot := self.NodeAtLive(liveCount-1, liveCount); slot >= 0 {
		return slot + 1
	}
	return self.size
}

// UnsetLive marks the liveIdx-th existing element empty without moving sibling
// Node addresses and reports whether an element was removed.
func (self *linkedNodes) UnsetLive(liveIdx int, liveCount int) bool {
	node, slot := self.NodeAtLive(liveIdx, liveCount)
	if node == nil {
		return false
	}
	*node = Node{}
	ex := self.syncTombs()
	ex.tombs = insertTomb(ex.tombs, int32(slot))
	return true
}

func (self *linkedNodes) syncTombs() *nodesExtra {
	ex := self.ensureExtra()
	if !ex.tombsInit || ex.tombsEpoch != atomic.LoadUint64(&astSyntaxErrEpoch) {
		self.rebuildTombs()
	}
	return ex
}

func (self *linkedNodes) rebuildTombs() {
	if self.extra == nil {
		return
	}
	cur := atomic.LoadUint64(&astSyntaxErrEpoch)
	self.extra.tombs = self.extra.tombs[:0]
	for i := 0; i < self.size; i++ {
		if !self.At(i).Exists() {
			self.extra.tombs = append(self.extra.tombs, int32(i))
		}
	}
	self.extra.tombsEpoch = cur
	self.extra.tombsInit = true
}

func (self *linkedNodes) MoveOne(source int, target int) {
	if source == target {
		return
	}
	if source < 0 || source >= self.size || target < 0 || target >= self.size {
		return
	}
	// reserve source
	n := *self.At(source)
	if source < target {
		// move every element (source,target] one step back
		for i := source; i < target; i++ {
			*self.At(i) = *self.At(i + 1)
		}
	} else {
		// move every element [target,source) one step forward
		for i := source; i > target; i-- {
			*self.At(i) = *self.At(i - 1)
		}
	}
	// set target
	*self.At(target) = n
	if self.extra != nil && self.extra.tombsInit {
		self.rebuildTombs()
	}
}

func (self *linkedNodes) Pop() {
	if self == nil || self.size == 0 {
		return
	}
	last := self.size - 1
	self.setRaw(last, Node{})
	self.size--
	if self.extra != nil && self.extra.tombsInit {
		if n := len(self.extra.tombs); n > 0 && int(self.extra.tombs[n-1]) == last {
			self.extra.tombs = self.extra.tombs[:n-1]
		}
	}
}

func (self *linkedNodes) Push(v Node) {
	i := self.size
	if i < len(self.head) {
		self.head[i] = v
		self.size = i + 1
		if !v.Exists() {
			ex := self.syncTombs()
			ex.tombs = insertTomb(ex.tombs, int32(i))
		}
		return
	}
	self.Set(i, v)
}

func (self *linkedNodes) Set(i int, v Node) {
	oldSize := self.size
	self.setRaw(i, v)
	if oldSize < i {
		ex := self.syncTombs()
		for gap := oldSize; gap < i; gap++ {
			ex.tombs = insertTomb(ex.tombs, int32(gap))
		}
	}
	if !v.Exists() {
		ex := self.syncTombs()
		ex.tombs = insertTomb(ex.tombs, int32(i))
	} else if ex := self.extra; ex != nil && ex.tombsInit {
		if ex.tombsEpoch != atomic.LoadUint64(&astSyntaxErrEpoch) {
			self.rebuildTombs()
		} else if len(ex.tombs) > 0 {
			ex.tombs = removeTomb(ex.tombs, int32(i))
		}
	}
}

func (self *linkedNodes) setRaw(i int, v Node) {
	if len(self.head) == 0 && self.extra == nil {
		self.head = new(nodeChunk)[:]
	}
	headLen := len(self.head)
	if i < headLen {
		self.head[i] = v
		if self.size <= i {
			self.size = i + 1
		}
		return
	}
	off := i - headLen
	a, b := off/_DEFAULT_NODE_CAP, off%_DEFAULT_NODE_CAP
	ex := self.ensureExtra()
	ex.growTailLength(a + 1)
	n := &ex.tail[a]
	if *n == nil {
		*n = new(nodeChunk)
	}
	(*n)[b] = v
	if self.size <= i {
		self.size = i + 1
	}
}

func (self *linkedNodes) ToSlice(con []Node) {
	if len(con) < self.size || self.size == 0 {
		return
	}
	headN := self.size
	if headN > len(self.head) {
		headN = len(self.head)
	}
	copy(con, self.head[:headN])
	rem := self.size - headN
	if rem <= 0 || self.extra == nil {
		return
	}
	con = con[headN:]
	for _, chunk := range self.extra.tail {
		limit := rem
		if limit > _DEFAULT_NODE_CAP {
			limit = _DEFAULT_NODE_CAP
		}
		copy(con, chunk[:limit])
		con = con[limit:]
		rem -= limit
		if rem <= 0 {
			break
		}
	}
}

func (self *linkedNodes) FromSlice(con []Node) {
	if self.extra != nil {
		self.extra.tombs = self.extra.tombs[:0]
		self.extra.tombsInit = false
		for i := range self.extra.tail {
			self.extra.tail[i] = nil
		}
		self.extra.tail = self.extra.tail[:0]
	}
	self.size = len(con)
	if self.size == 0 {
		return
	}
	for idx := range con {
		if !con[idx].Exists() {
			ex := self.ensureExtra()
			if !ex.tombsInit {
				ex.tombsEpoch = atomic.LoadUint64(&astSyntaxErrEpoch)
				ex.tombsInit = true
			}
			ex.tombs = append(ex.tombs, int32(idx))
		}
	}
	if len(self.head) == 0 {
		if self.size <= _DEFAULT_NODE_CAP {
			self.head = new(nodeChunk)[:]
		} else {
			self.head = make([]Node, self.size)
		}
	}
	headLen := len(self.head)
	if self.size <= headLen {
		copy(self.head[:self.size], con)
		return
	}
	copy(self.head, con[:headLen])
	con = con[headLen:]
	nChunks := (len(con) + _DEFAULT_NODE_CAP - 1) / _DEFAULT_NODE_CAP
	ex := self.ensureExtra()
	if cap(ex.tail) < nChunks {
		c := nChunks + nChunks>>_APPEND_GROW_SHIFT
		ex.tail = make([]*nodeChunk, nChunks, c)
	} else {
		ex.tail = ex.tail[:nChunks]
	}
	for i := 0; i < nChunks; i++ {
		chunk := new(nodeChunk)
		limit := len(con)
		if limit > _DEFAULT_NODE_CAP {
			limit = _DEFAULT_NODE_CAP
		}
		copy(chunk[:limit], con[:limit])
		ex.tail[i] = chunk
		con = con[limit:]
	}
}

type pairChunk [_DEFAULT_NODE_CAP]Pair

const _L_TOMBSTONE = ^uint(0)

var tombstonePair = Pair{Value: Node{t: _V_NONE, l: _L_TOMBSTONE}}

func (self *Pair) isUnset() bool {
	return self.Value.t == _V_NONE && self.Value.l == _L_TOMBSTONE
}

type pairsExtra struct {
	tail       []*pairChunk
	tailBuf    [2]*pairChunk
	tombs      []int32
	tombsEpoch uint64
	tombsInit  bool
	hasDupKey  bool
}

func (ex *pairsExtra) growTailLength(l int) {
	if l <= len(ex.tail) {
		return
	}
	if ex.tail == nil && l <= len(ex.tailBuf) {
		ex.tail = ex.tailBuf[:l]
		return
	}
	c := cap(ex.tail)
	for c < l {
		c += 1 + c>>_APPEND_GROW_SHIFT
	}
	if c == cap(ex.tail) {
		ex.tail = ex.tail[:l]
		return
	}
	tmp := make([]*pairChunk, l, c)
	copy(tmp, ex.tail)
	ex.tail = tmp
}

type linkedPairs struct {
	index map[string]int
	head  []Pair
	extra *pairsExtra
	size  int
}

type defaultLinkedPairs struct {
	v       linkedPairs
	headBuf pairChunk
}

func newDefaultLinkedPairs() *linkedPairs {
	s := new(defaultLinkedPairs)
	s.v.head = s.headBuf[:]
	return &s.v
}

func (self *linkedPairs) ensureExtra() *pairsExtra {
	if self.extra == nil {
		self.extra = new(pairsExtra)
	}
	return self.extra
}

func (self *linkedPairs) BuildIndex() {
	if self.index == nil {
		self.index = make(map[string]int, self.size)
	} else if len(self.index) > 0 {
		for k := range self.index {
			delete(self.index, k)
		}
	}
	if self.extra != nil {
		self.extra.hasDupKey = false
	}
	n := self.size
	headN := n
	if headN > len(self.head) {
		headN = len(self.head)
	}
	live := 0
	for i := 0; i < headN; i++ {
		p := &self.head[i]
		if !p.isUnset() {
			self.index[p.Key] = i
			live++
		}
	}
	if n > headN && self.extra != nil {
		idx := headN
		for _, chunk := range self.extra.tail {
			limit := _DEFAULT_NODE_CAP
			if rem := n - idx; rem < limit {
				limit = rem
			}
			for j := 0; j < limit; j++ {
				p := &chunk[j]
				if !p.isUnset() {
					self.index[p.Key] = idx + j
					live++
				}
			}
			idx += limit
			if idx >= n {
				break
			}
		}
	}
	if len(self.index) < live {
		self.ensureExtra().hasDupKey = true
	}
}

func (self *linkedPairs) Cap() int {
	if self == nil {
		return 0
	}
	c := len(self.head)
	if c == 0 && self.extra == nil {
		return _DEFAULT_NODE_CAP
	}
	if self.extra != nil {
		c += len(self.extra.tail) * _DEFAULT_NODE_CAP
	}
	return c
}

func (self *linkedPairs) Len() int {
	if self == nil {
		return 0
	}
	return self.size
}

func (self *linkedPairs) At(i int) *Pair {
	if self == nil || uint(i) >= uint(self.size) {
		return nil
	}
	if i < len(self.head) {
		return &self.head[i]
	}
	if self.extra != nil {
		off := i - len(self.head)
		a, b := off/_DEFAULT_NODE_CAP, off%_DEFAULT_NODE_CAP
		if a < len(self.extra.tail) {
			return &self.extra.tail[a][b]
		}
	}
	return nil
}

// PairAtLive resolves the liveIdx-th live object pair (0 <= liveIdx < liveCount)
// and returns both its stable chunked *Pair pointer and physical slot index.
// Physical slots [0, size) include tombstones; liveCount counts non-tombstoned pairs.
func (self *linkedPairs) PairAtLive(liveIdx int, liveCount int) (*Pair, int) {
	if self == nil || liveIdx < 0 || liveIdx >= liveCount {
		return nil, -1
	}
	if self.size == liveCount {
		return self.At(liveIdx), liveIdx
	}
	if ex := self.extra; ex != nil && ex.tombsInit && len(ex.tombs) > 0 &&
		ex.tombsEpoch == atomic.LoadUint64(&astSyntaxErrEpoch) &&
		self.size-len(ex.tombs) == liveCount {
		slot := resolveLiveSlot(ex.tombs, liveIdx)
		if v := self.At(slot); v != nil && v.Value.Exists() {
			return v, slot
		}
	}
	for slot := 0; slot < self.size; slot++ {
		v := self.At(slot)
		if v != nil && v.Value.Exists() {
			if liveIdx == 0 {
				return v, slot
			}
			liveIdx--
		}
	}
	return nil, -1
}

// visibleSlots bounds a bulk read by the receiver's logical length, even
// when a shallow copy shares tombstones or a subsequently appended tail.
func (self *linkedPairs) visibleSlots(liveCount int) int {
	if self == nil {
		return 0
	}
	if liveCount >= self.size {
		return self.size
	}
	return self.visiblePrefixSlots(liveCount)
}

func (self *linkedPairs) visiblePrefixSlots(liveCount int) int {
	if liveCount == 0 {
		return 0
	}
	if _, slot := self.PairAtLive(liveCount-1, liveCount); slot >= 0 {
		return slot + 1
	}
	return self.size
}

func (self *linkedPairs) Push(v Pair) {
	i := self.size
	if self.index == nil {
		if i >= _Threshold_Index {
			self.BuildIndex()
		} else if i < len(self.head) {
			self.head[i] = v
			self.size = i + 1
			if !v.Value.Exists() {
				ex := self.syncTombs()
				ex.tombs = insertTomb(ex.tombs, int32(i))
			}
			return
		} else {
			self.set(i, v)
			if !v.Value.Exists() {
				ex := self.syncTombs()
				ex.tombs = insertTomb(ex.tombs, int32(i))
			}
			return
		}
	}
	self.set(i, v)
	if !v.Value.Exists() {
		ex := self.syncTombs()
		ex.tombs = insertTomb(ex.tombs, int32(i))
	}
	if v.isUnset() {
		return
	}
	prevLen := len(self.index)
	self.index[v.Key] = i
	if len(self.index) == prevLen {
		self.ensureExtra().hasDupKey = true
	}
}

func (self *linkedPairs) push(key string, val Node) {
	i := self.size
	if self.index == nil {
		if i < len(self.head) {
			self.head[i] = Pair{Key: key, Value: val}
			self.size = i + 1
			if !val.Exists() {
				ex := self.syncTombs()
				ex.tombs = insertTomb(ex.tombs, int32(i))
			}
			return
		}
		self.set(i, Pair{Key: key, Value: val})
		if !val.Exists() {
			ex := self.syncTombs()
			ex.tombs = insertTomb(ex.tombs, int32(i))
		}
		return
	}
	self.set(i, Pair{Key: key, Value: val})
	if !val.Exists() {
		ex := self.syncTombs()
		ex.tombs = insertTomb(ex.tombs, int32(i))
	}
	prevLen := len(self.index)
	self.index[key] = i
	if len(self.index) == prevLen {
		self.ensureExtra().hasDupKey = true
	}
}

func (self *linkedPairs) Pop() {
	if self == nil || self.size == 0 {
		return
	}
	last := self.size - 1
	self.Unset(last)
	self.size--
	if self.extra != nil && self.extra.tombsInit {
		if n := len(self.extra.tombs); n > 0 && int(self.extra.tombs[n-1]) == last {
			self.extra.tombs = self.extra.tombs[:n-1]
		}
	}
}

// Unset replaces physical slot i with a tombstone without moving chunked Node
// addresses, repairs the key index for duplicate keys, and reports whether slot
// i previously held a live pair.
func (self *linkedPairs) Unset(i int) bool {
	if self == nil {
		return false
	}
	p := self.At(i)
	if p == nil || p.isUnset() {
		return false
	}
	key := p.Key
	*p = tombstonePair
	ex := self.syncTombs()
	ex.tombs = insertTomb(ex.tombs, int32(i))
	if self.index != nil {
		self.reindexKey(key)
	}
	return true
}

func (self *linkedPairs) syncTombs() *pairsExtra {
	ex := self.ensureExtra()
	if !ex.tombsInit || ex.tombsEpoch != atomic.LoadUint64(&astSyntaxErrEpoch) {
		self.rebuildTombs()
	}
	return ex
}

func (self *linkedPairs) rebuildTombs() {
	if self.extra == nil {
		return
	}
	cur := atomic.LoadUint64(&astSyntaxErrEpoch)
	self.extra.tombs = self.extra.tombs[:0]
	for i := 0; i < self.size; i++ {
		if p := self.At(i); p != nil && !p.Value.Exists() {
			self.extra.tombs = append(self.extra.tombs, int32(i))
		}
	}
	self.extra.tombsEpoch = cur
	self.extra.tombsInit = true
}

// UnsetLive tombstones the liveIdx-th non-tombstoned pair (0 <= liveIdx < liveCount)
// via the single Unset entry point so Node never mutates tombstones or indexes directly.
func (self *linkedPairs) UnsetLive(liveIdx int, liveCount int) bool {
	_, slot := self.PairAtLive(liveIdx, liveCount)
	if slot < 0 {
		return false
	}
	return self.Unset(slot)
}

// Replace writes v into physical slot i while keeping self.index consistent
// if slot i previously held a live pair with a different key.
func (self *linkedPairs) Replace(i int, v Pair) {
	var prevKey string
	hadPrev := false
	oldSize := self.size
	if self.index != nil && i >= 0 && i < oldSize {
		if old := self.At(i); old != nil && !old.isUnset() && (v.isUnset() || old.Key != v.Key) {
			prevKey, hadPrev = old.Key, true
		}
	}
	self.set(i, v)
	if oldSize < i {
		ex := self.syncTombs()
		for gap := oldSize; gap < i; gap++ {
			ex.tombs = insertTomb(ex.tombs, int32(gap))
		}
	}
	if !v.Value.Exists() {
		ex := self.syncTombs()
		ex.tombs = insertTomb(ex.tombs, int32(i))
	} else if ex := self.extra; ex != nil && ex.tombsInit {
		if ex.tombsEpoch != atomic.LoadUint64(&astSyntaxErrEpoch) {
			self.rebuildTombs()
		} else if len(ex.tombs) > 0 {
			ex.tombs = removeTomb(ex.tombs, int32(i))
		}
	}
	if self.index != nil {
		if !v.isUnset() {
			if cur, ok := self.index[v.Key]; ok {
				if cur != i {
					self.ensureExtra().hasDupKey = true
				}
				if i >= cur {
					self.index[v.Key] = i
				}
			} else {
				self.index[v.Key] = i
			}
		}
		if hadPrev {
			self.reindexKey(prevKey)
		}
	}
}

// reindexKey repairs the index entry for key after a pair with that key was
// replaced by a tombstone. Objects may contain duplicate keys and Get trusts
// the index on a miss, so dropping the entry outright would hide a remaining
// live duplicate; instead re-point it to the last live pair with that key
// (matching BuildIndex) or delete it when none is left.
func (self *linkedPairs) reindexKey(key string) {
	if self.index == nil {
		return
	}
	if j, ok := self.index[key]; ok {
		if p := self.At(j); p != nil && p.Key == key && !p.isUnset() {
			return
		}
	}
	delete(self.index, key)
	if self.extra == nil || !self.extra.hasDupKey {
		return
	}
	for j := self.size - 1; j >= 0; j-- {
		if p := self.At(j); p != nil && p.Key == key && !p.isUnset() {
			self.index[key] = j
			return
		}
	}
}

func (self *linkedPairs) Set(i int, v Pair) {
	self.Replace(i, v)
}

func (self *linkedPairs) set(i int, v Pair) {
	if len(self.head) == 0 && self.extra == nil {
		self.head = new(pairChunk)[:]
	}
	headLen := len(self.head)
	if i < headLen {
		self.head[i] = v
		if self.size <= i {
			self.size = i + 1
		}
		return
	}
	off := i - headLen
	a, b := off/_DEFAULT_NODE_CAP, off%_DEFAULT_NODE_CAP
	ex := self.ensureExtra()
	ex.growTailLength(a + 1)
	n := &ex.tail[a]
	if *n == nil {
		*n = new(pairChunk)
	}
	(*n)[b] = v
	if self.size <= i {
		self.size = i + 1
	}
}

// linear search
func (self *linkedPairs) Get(key string) (*Pair, int) {
	if self.index != nil {
		// fast-path
		i, ok := self.index[key]
		if ok {
			n := self.At(i)
			if n != nil && n.Key == key && !n.isUnset() {
				return n, i
			}
			// fallback
			goto linear_search
		} else {
			return nil, -1
		}
	}
linear_search:
	headN := self.size
	if headN > len(self.head) {
		headN = len(self.head)
	}
	for i := 0; i < headN; i++ {
		if n := &self.head[i]; n.Key == key && !n.isUnset() {
			return n, i
		}
	}
	rem := self.size - headN
	if rem <= 0 || self.extra == nil {
		return nil, -1
	}
	base := headN
	for _, chunk := range self.extra.tail {
		limit := _DEFAULT_NODE_CAP
		if rem < limit {
			limit = rem
		}
		for j := 0; j < limit; j++ {
			if n := &chunk[j]; n.Key == key && !n.isUnset() {
				return n, base + j
			}
		}
		base += limit
		rem -= limit
		if rem <= 0 {
			break
		}
	}
	return nil, -1
}

func (self *linkedPairs) ToSlice(con []Pair) {
	if len(con) < self.size || self.size == 0 {
		return
	}
	headN := self.size
	if headN > len(self.head) {
		headN = len(self.head)
	}
	copy(con, self.head[:headN])
	rem := self.size - headN
	if rem <= 0 || self.extra == nil {
		return
	}
	con = con[headN:]
	for _, chunk := range self.extra.tail {
		limit := rem
		if limit > _DEFAULT_NODE_CAP {
			limit = _DEFAULT_NODE_CAP
		}
		copy(con, chunk[:limit])
		con = con[limit:]
		rem -= limit
		if rem <= 0 {
			break
		}
	}
}

func (self *linkedPairs) ToMap(con map[string]Node) {
	n := self.size
	headN := n
	if headN > len(self.head) {
		headN = len(self.head)
	}
	for i := 0; i < headN; i++ {
		p := &self.head[i]
		if !p.isUnset() {
			con[p.Key] = p.Value
		}
	}
	rem := n - headN
	if rem <= 0 || self.extra == nil {
		return
	}
	for _, chunk := range self.extra.tail {
		limit := _DEFAULT_NODE_CAP
		if rem < limit {
			limit = rem
		}
		for j := 0; j < limit; j++ {
			p := &chunk[j]
			if !p.isUnset() {
				con[p.Key] = p.Value
			}
		}
		rem -= limit
		if rem <= 0 {
			break
		}
	}
}

func (self *linkedPairs) copyPairs(to []Pair, from []Pair, base int, l int) {
	copy(to, from)
	if self.index != nil {
		dup := false
		for i := 0; i < l; i++ {
			if !from[i].isUnset() {
				prevLen := len(self.index)
				self.index[from[i].Key] = base + i
				if len(self.index) == prevLen {
					dup = true
				}
			}
		}
		if dup {
			self.ensureExtra().hasDupKey = true
		}
	}
}

func (self *linkedPairs) FromSlice(con []Pair) {
	if self.index != nil && len(self.index) > 0 {
		for k := range self.index {
			delete(self.index, k)
		}
	}
	if self.extra != nil {
		self.extra.tombs = self.extra.tombs[:0]
		self.extra.tombsInit = false
		for i := range self.extra.tail {
			self.extra.tail[i] = nil
		}
		self.extra.tail = self.extra.tail[:0]
		self.extra.hasDupKey = false
	}
	self.size = len(con)
	if self.size == 0 {
		return
	}
	for idx := range con {
		if !con[idx].Value.Exists() {
			ex := self.ensureExtra()
			if !ex.tombsInit {
				ex.tombsEpoch = atomic.LoadUint64(&astSyntaxErrEpoch)
				ex.tombsInit = true
			}
			ex.tombs = append(ex.tombs, int32(idx))
		}
	}
	if len(self.head) == 0 {
		if self.size <= _DEFAULT_NODE_CAP {
			self.head = new(pairChunk)[:]
		} else {
			self.head = make([]Pair, self.size)
		}
	}
	headLen := len(self.head)
	if self.size <= headLen {
		self.copyPairs(self.head[:self.size], con, 0, self.size)
		return
	}
	self.copyPairs(self.head, con[:headLen], 0, headLen)
	con = con[headLen:]
	nChunks := (len(con) + _DEFAULT_NODE_CAP - 1) / _DEFAULT_NODE_CAP
	ex := self.ensureExtra()
	if cap(ex.tail) < nChunks {
		c := nChunks + nChunks>>_APPEND_GROW_SHIFT
		ex.tail = make([]*pairChunk, nChunks, c)
	} else {
		ex.tail = ex.tail[:nChunks]
	}
	base := headLen
	for i := 0; i < nChunks; i++ {
		chunk := new(pairChunk)
		limit := len(con)
		if limit > _DEFAULT_NODE_CAP {
			limit = _DEFAULT_NODE_CAP
		}
		self.copyPairs(chunk[:limit], con[:limit], base, limit)
		ex.tail[i] = chunk
		base += limit
		con = con[limit:]
	}
}

func (self *linkedPairs) Less(i, j int) bool {
	return lessFrom(self.At(i).Key, self.At(j).Key, 0)
}

func (self *linkedPairs) Swap(i, j int) {
	a, b := self.At(i), self.At(j)
	*a, *b = *b, *a
}

func (self *linkedPairs) Sort() {
	sort.Stable(self)
	if self.extra != nil && self.extra.tombsInit {
		self.rebuildTombs()
	}
	if self.index != nil {
		for k := range self.index {
			delete(self.index, k)
		}
		self.BuildIndex()
	}
}

// Compare two strings from the pos d.
func lessFrom(a, b string, d int) bool {
	l := len(a)
	if l > len(b) {
		l = len(b)
	}
	for i := d; i < l; i++ {
		if a[i] == b[i] {
			continue
		}
		return a[i] < b[i]
	}
	return len(a) < len(b)
}

type parseObjectStack struct {
	parser     Parser
	v          linkedPairs
	headBuf    pairChunk
	sharedSlab sharedRawSlab
}

type parseArrayStack struct {
	parser  Parser
	v       linkedNodes
	headBuf nodeChunk
}

func newLazyArray(p *Parser) Node {
	s := new(parseArrayStack)
	s.parser = *p
	s.v.head = s.headBuf[:]
	return Node{
		t: _V_ARRAY_LAZY,
		p: unsafe.Pointer(s),
	}
}

func newLazyObject(p *Parser) Node {
	s := new(parseObjectStack)
	s.parser = *p
	s.v.head = s.headBuf[:]
	return Node{
		t: _V_OBJECT_LAZY,
		p: unsafe.Pointer(s),
	}
}

func (self *Node) getParserAndArrayStack() (*Parser, *parseArrayStack) {
	stack := (*parseArrayStack)(self.p)
	return &stack.parser, stack
}

func (self *Node) getParserAndObjectStack() (*Parser, *parseObjectStack) {
	stack := (*parseObjectStack)(self.p)
	return &stack.parser, stack
}
