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
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/bytedance/sonic/internal/native/types"
	"github.com/stretchr/testify/require"
)

func TestDynamicSetBuildsIndexAcrossThreshold(t *testing.T) {
	root := NewObject(nil)
	var heldFirst, heldMid *Node

	for i := 0; i < 128; i++ {
		k := "k_" + strconv.Itoa(i)
		existed, err := root.Set(k, NewNumber(strconv.Itoa(i)))
		require.NoError(t, err)
		require.False(t, existed)
		if i == 0 {
			heldFirst = root.Get(k)
		}
		if i == _Threshold_Index {
			heldMid = root.Get(k)
		}
	}

	lp := (*linkedPairs)(root.p)
	require.NotNil(t, lp.index, "dynamic Set crossing _Threshold_Index must build key index")
	require.False(t, lp.extra != nil && lp.extra.hasDupKey)
	require.Equal(t, 128, root.len())

	// Pointer stability across threshold crossing and tail growth.
	require.Same(t, heldFirst, root.Get("k_0"))
	require.Same(t, heldMid, root.Get("k_"+strconv.Itoa(_Threshold_Index)))

	// Update existing, unset, re-set across indexed object.
	existed, err := root.Set("k_100", NewNumber("9999"))
	require.NoError(t, err)
	require.True(t, existed)
	v, err := root.Get("k_100").Int64()
	require.NoError(t, err)
	require.Equal(t, int64(9999), v)

	ok, err := root.Unset("k_50")
	require.NoError(t, err)
	require.True(t, ok)
	require.Nil(t, root.Get("k_50"))

	existed, err = root.Set("k_50", NewNumber("5050"))
	require.NoError(t, err)
	require.False(t, existed)
	v, err = root.Get("k_50").Int64()
	require.NoError(t, err)
	require.Equal(t, int64(5050), v)
}

func TestLinkedPairsHasDupKeyAndUnsetParity(t *testing.T) {
	// Unique keys: hasDupKey stays false, Unset removes cleanly in O(1).
	uniqueObj := NewObject(nil)
	for i := 0; i < 64; i++ {
		_, err := uniqueObj.Set("u_"+strconv.Itoa(i), NewNumber(strconv.Itoa(i)))
		require.NoError(t, err)
	}
	lpUnique := (*linkedPairs)(uniqueObj.p)
	require.NotNil(t, lpUnique.index)
	require.False(t, lpUnique.extra != nil && lpUnique.extra.hasDupKey)

	for i := 0; i < 64; i += 2 {
		ok, err := uniqueObj.Unset("u_" + strconv.Itoa(i))
		require.NoError(t, err)
		require.True(t, ok)
		require.Nil(t, uniqueObj.Get("u_"+strconv.Itoa(i)))
	}
	for i := 1; i < 64; i += 2 {
		v, err := uniqueObj.Get("u_" + strconv.Itoa(i)).Int64()
		require.NoError(t, err)
		require.Equal(t, int64(i), v)
	}

	// Duplicate keys present before crossing _Threshold_Index via Push.
	dupPairs := make([]Pair, 0, _Threshold_Index)
	dupPairs = append(dupPairs, NewPair("dup", NewNumber("1")))
	for i := 0; i < _Threshold_Index-2; i++ {
		dupPairs = append(dupPairs, NewPair("k_"+strconv.Itoa(i), NewNumber(strconv.Itoa(i))))
	}
	dupPairs = append(dupPairs, NewPair("dup", NewNumber("2")))
	dupObj := NewObject(dupPairs)
	// Push 33rd key triggers BuildIndex and must set hasDupKey=true.
	_, err := dupObj.Set("trigger", NewNumber("33"))
	require.NoError(t, err)
	lpDup := (*linkedPairs)(dupObj.p)
	require.NotNil(t, lpDup.index)
	require.True(t, lpDup.extra != nil && lpDup.extra.hasDupKey)

	v, err := dupObj.Get("dup").Int64()
	require.NoError(t, err)
	require.Equal(t, int64(2), v)

	ok, err := dupObj.Unset("dup")
	require.NoError(t, err)
	require.True(t, ok)
	v, err = dupObj.Get("dup").Int64()
	require.NoError(t, err)
	require.Equal(t, int64(1), v)

	ok, err = dupObj.Unset("dup")
	require.NoError(t, err)
	require.True(t, ok)
	require.Nil(t, dupObj.Get("dup"))

	// SortKeys recomputes hasDupKey cleanly.
	require.NoError(t, dupObj.SortKeys(false))
	require.False(t, lpDup.extra != nil && lpDup.extra.hasDupKey)
}

func TestTombstoneLiveIndexAndIteratorParity(t *testing.T) {
	// Test both <=8 tombstones (linear fast path) and >8 tombstones (binary search path).
	const total = 120
	nodes := make([]Node, total)
	pairs := make([]Pair, total)
	for i := 0; i < total; i++ {
		nodes[i] = NewNumber(strconv.Itoa(i))
		pairs[i] = NewPair(fmt.Sprintf("k%03d", i), NewNumber(strconv.Itoa(i)))
	}
	arr := NewArray(nodes)
	obj := NewObject(pairs)

	expected := make([]int, total)
	for i := range expected {
		expected[i] = i
	}

	// Delete head, middle, and scattered elements across multiple chunks (25 tombstones total).
	deleteLiveIdxs := []int{0, 0, 5, 10, 15, 16, 17, 20, 30, 40, 50, 60, 70, 80, 90, 1, 2, 3, 4, 12, 24, 36, 48, 55, 65}
	for _, idx := range deleteLiveIdxs {
		if idx >= len(expected) {
			continue
		}
		okA, errA := arr.UnsetByIndex(idx)
		require.NoError(t, errA)
		require.True(t, okA)
		okO, errO := obj.UnsetByIndex(idx)
		require.NoError(t, errO)
		require.True(t, okO)
		expected = append(expected[:idx], expected[idx+1:]...)

		// Verify every live Index(j) matches expected.
		require.Equal(t, len(expected), arr.len())
		require.Equal(t, len(expected), obj.len())
		for j, want := range expected {
			gotA, err := arr.Index(j).Int64()
			require.NoError(t, err)
			require.Equal(t, int64(want), gotA)

			gotO, err := obj.Index(j).Int64()
			require.NoError(t, err)
			require.Equal(t, int64(want), gotO)

			pr := obj.IndexPair(j)
			require.NotNil(t, pr)
			require.Equal(t, fmt.Sprintf("k%03d", want), pr.Key)
		}
	}

	// Verify ForEach & Values/Properties iterators match expected live order & Sequence.Index.
	var gotArr []int
	require.NoError(t, arr.ForEach(func(path Sequence, node *Node) bool {
		require.Equal(t, len(gotArr), path.Index)
		v, err := node.Int64()
		require.NoError(t, err)
		gotArr = append(gotArr, int(v))
		return true
	}))
	require.Equal(t, expected, gotArr)

	var gotObj []int
	require.NoError(t, obj.ForEach(func(path Sequence, node *Node) bool {
		require.Equal(t, len(gotObj), path.Index)
		require.NotNil(t, path.Key)
		require.Equal(t, fmt.Sprintf("k%03d", expected[len(gotObj)]), *path.Key)
		v, err := node.Int64()
		require.NoError(t, err)
		gotObj = append(gotObj, int(v))
		return true
	}))
	require.Equal(t, expected, gotObj)

	// Unset trailing items then Pop to exercise tombstone tail trimming.
	lastLive := len(expected) - 1
	ok, err := arr.UnsetByIndex(lastLive)
	require.NoError(t, err)
	require.True(t, ok)
	expected = expected[:lastLive]
	require.NoError(t, arr.Pop())
	expected = expected[:len(expected)-1]
	require.Equal(t, len(expected), arr.len())
	for j, want := range expected {
		gotA, err := arr.Index(j).Int64()
		require.NoError(t, err)
		require.Equal(t, int64(want), gotA)
	}

	// Move with tombstones present must keep live order & tombs consistent.
	require.NoError(t, arr.Move(2, 10))
	moved := expected[10]
	expected = append(expected[:10], expected[11:]...)
	expected = append(expected[:2], append([]int{moved}, expected[2:]...)...)
	for j, want := range expected {
		gotA, err := arr.Index(j).Int64()
		require.NoError(t, err)
		require.Equal(t, int64(want), gotA)
	}

	// SortKeys on object with tombstones must keep live Index and Get consistent.
	require.NoError(t, obj.SortKeys(false))
	var sortedKeys []string
	require.NoError(t, obj.ForEach(func(path Sequence, node *Node) bool {
		require.Equal(t, len(sortedKeys), path.Index)
		sortedKeys = append(sortedKeys, *path.Key)
		return true
	}))
	require.Equal(t, obj.len(), len(sortedKeys))
	for j, k := range sortedKeys {
		pr := obj.IndexPair(j)
		require.NotNil(t, pr)
		require.Equal(t, k, pr.Key)
		require.True(t, obj.Get(k).Exists())
	}
}

func TestIteratorPartiallyLazyAndShallowCopy(t *testing.T) {
	// Partially parsed lazy array: Index(0) then Values() iteration.
	p := NewParser(`[10, 20, 30, 40]`)
	arr, perr := p.Parse()
	require.Zero(t, perr)
	v0, err := arr.Index(0).Int64()
	require.NoError(t, err)
	require.Equal(t, int64(10), v0)

	it, err := arr.Values()
	require.NoError(t, err)
	var got []int64
	for it.HasNext() {
		var n Node
		require.True(t, it.Next(&n))
		v, err := n.Int64()
		require.NoError(t, err)
		got = append(got, v)
	}
	require.Equal(t, []int64{10, 20, 30, 40}, got)

	// Shallow copy visibility bound: appending to original must not leak into copy's iterator.
	orig := NewArray([]Node{NewNumber("1"), NewNumber("2"), NewNumber("3")})
	copyNode := orig
	require.NoError(t, orig.Add(NewNumber("4")))
	var copyVals []int64
	require.NoError(t, copyNode.ForEach(func(path Sequence, node *Node) bool {
		v, err := node.Int64()
		require.NoError(t, err)
		copyVals = append(copyVals, v)
		return true
	}))
	require.Equal(t, []int64{1, 2, 3}, copyVals)
}

func TestCompactContainerHeaderSizes(t *testing.T) {
	require.LessOrEqual(t, int(unsafe.Sizeof(Node{})), 24)
	require.LessOrEqual(t, int(unsafe.Sizeof(Pair{})), 40)
	require.LessOrEqual(t, int(unsafe.Sizeof(linkedNodes{})), 40)
	require.LessOrEqual(t, int(unsafe.Sizeof(linkedPairs{})), 48)
}

func TestSharedNodeConcurrentReadStress(t *testing.T) {
	const src = `{"obj":{"k1":"v1","k2":[10,20,{"deep":true}]},"arr":[{"x":1},{"x":2}]}`
	for round := 0; round < 50; round++ {
		root1 := NewRawConcurrentRead(src)
		root2, perr := NewParser(src).Parse()
		require.Zero(t, perr)
		require.NoError(t, root2.LoadAll())

		for _, root := range []*Node{&root1, &root2} {
			var wg sync.WaitGroup
			for g := 0; g < 8; g++ {
				wg.Add(1)
				go func(id int) {
					defer wg.Done()
					require.Equal(t, V_OBJECT, root.TypeSafe())
					require.True(t, root.Exists())
					require.True(t, root.Valid())
					require.NoError(t, root.Check())
					_, err := root.Raw()
					require.NoError(t, err)
					_, err = root.MarshalJSON()
					require.NoError(t, err)
					v, err := root.Get("obj").Get("k2").Index(2).Get("deep").Bool()
					require.NoError(t, err)
					require.True(t, v)
					if id%2 == 0 {
						_, err := root.Get("arr").Array()
						require.NoError(t, err)
						m, err := root.Get("obj").MapUseNumber()
						require.NoError(t, err)
						require.Equal(t, "v1", m["k1"])
					} else {
						cnt := 0
						require.NoError(t, root.Get("arr").ForEach(func(path Sequence, node *Node) bool {
							cnt++
							return true
						}))
						require.Equal(t, 2, cnt)
						_, err := root.Interface()
						require.NoError(t, err)
					}
				}(g)
			}
			wg.Wait()
		}
	}
}

func TestEagerNodeSlabParityAndPointerStability(t *testing.T) {
	corpus := []string{
		`[]`,
		`{}`,
		`[1,2,3]`,
		`{"a":1,"b":"hello","c":true,"d":false,"e":null}`,
		`{"esc\"key":"line1\nline2\u4e2d\ud800","rawctrl":"a` + "\x01" + `b","num":1e999,"neg0":-0}`,
		`{"dup":1,"mid":[{},[],[{"x":"y"}]],"dup":2}`,
		`[{"id":0,"v":"a"},{"id":1,"v":"b"},{"id":2,"v":"c"}]`,
		strings.Repeat("[", 48) + `{"k":"v"}` + strings.Repeat("]", 48),
	}
	// Add a >32-key object to cover BuildIndex on eager slab objects.
	var bigObj strings.Builder
	bigObj.WriteByte('{')
	for i := 0; i < 64; i++ {
		if i > 0 {
			bigObj.WriteByte(',')
		}
		fmt.Fprintf(&bigObj, `"k%02d":%d`, i, i)
	}
	bigObj.WriteString(`,"k05":999}`)
	corpus = append(corpus, bigObj.String())

	for _, src := range corpus {
		pNew := Parser{s: src, mode: parseModeEager}
		got, errNew := pNew.Parse()
		require.Zero(t, errNew, "src=%q", src)

		// Compare directly against legacy recursive decodeArray/decodeObject
		// (using parseModeSkipChildren-free default container path).
		pOld := Parser{s: src, mode: parseModeLoadOnceRoot}
		var want Node
		var errOld types.ParsingError
		switch src[0] {
		case '[':
			pOld.p = 1
			want, errOld = pOld.decodeArray(newDefaultLinkedNodes())
		case '{':
			pOld.p = 1
			want, errOld = pOld.decodeObject(newDefaultLinkedPairs())
		default:
			want, errOld = pOld.Parse()
		}
		require.Zero(t, errOld, "src=%q", src)
		require.Equal(t, pOld.p, pNew.p, "consumed pos mismatch for %q", src)

		gotJSON, err := got.MarshalJSON()
		require.NoError(t, err)
		wantJSON, err := want.MarshalJSON()
		require.NoError(t, err)
		require.Equal(t, string(wantJSON), string(gotJSON), "JSON mismatch for %q", src)

		// Also verify lazy root -> loadAllIndex(false)/loadAllKey(false) -> InterfaceUseNumber() parity.
		pLazy := NewParser(src)
		lazyRoot, errLazy := pLazy.Parse()
		require.Zero(t, errLazy, "src=%q", src)
		lazyIface, err := lazyRoot.InterfaceUseNumber()
		require.NoError(t, err, "src=%q", src)
		gotIface, err := got.InterfaceUseNumber()
		require.NoError(t, err, "src=%q", src)
		require.Equal(t, gotIface, lazyIface, "lazy InterfaceUseNumber() mismatch for %q", src)

		// Verify exact head slice has full-slice cap == len so append cannot alias siblings.
		if got.Type() == V_ARRAY && got.len() > 0 {
			ln := (*linkedNodes)(got.p)
			require.Equal(t, len(ln.head), cap(ln.head))
		}
		if got.Type() == V_OBJECT && got.len() > 0 {
			lp := (*linkedPairs)(got.p)
			require.Equal(t, len(lp.head), cap(lp.head))
		}
	}

	// Malformed JSON error code and cursor parity between eager and legacy decoder.
	badCorpus := []string{
		`[`,
		`{`,
		`[1,`,
		`[1 2]`,
		`{"a"}`,
		`{"a":}`,
		`{"a":1,}`,
		`{"a":1 "b":2}`,
		`{"a\x":1}`,
	}
	for _, src := range badCorpus {
		pNew := Parser{s: src, mode: parseModeEager}
		_, errNew := pNew.Parse()
		require.NotZero(t, errNew, "expected error for %q", src)

		pOld := Parser{s: src, mode: parseModeLoadOnceRoot}
		var errOld types.ParsingError
		switch src[0] {
		case '[':
			pOld.p = 1
			_, errOld = pOld.decodeArray(newDefaultLinkedNodes())
		case '{':
			pOld.p = 1
			_, errOld = pOld.decodeObject(newDefaultLinkedPairs())
		}
		require.Equal(t, errOld, errNew, "error code mismatch for %q", src)
		require.Equal(t, pOld.p, pNew.p, "error pos mismatch for %q", src)
	}
	pTrunc := Parser{s: `[{"a":[1,2`, mode: parseModeEager}
	_, errTrunc := pTrunc.Parse()
	require.Equal(t, types.ERR_EOF, errTrunc)
	require.Equal(t, len(pTrunc.s), pTrunc.p)

	// Depth overflow > 4096 must fail cleanly with ERR_RECURSE_EXCEED_MAX.
	tooDeep := strings.Repeat("[", types.MAX_RECURSE+1) + "0" + strings.Repeat("]", types.MAX_RECURSE+1)
	pDeep := Parser{s: tooDeep, mode: parseModeEager}
	_, derr := pDeep.Parse()
	require.Equal(t, types.ERR_RECURSE_EXCEED_MAX, derr)

	// Pointer stability when an exact-slab eager container overflows into extra.tail on Add/Set.
	pArr := Parser{s: `[10,20,30]`, mode: parseModeEager}
	arr, errA := pArr.Parse()
	require.Zero(t, errA)
	held0 := arr.Index(0)
	held2 := arr.Index(2)
	for i := 3; i < 40; i++ {
		require.NoError(t, arr.Add(NewNumber(strconv.Itoa(i*10))))
	}
	require.Same(t, held0, arr.Index(0))
	require.Same(t, held2, arr.Index(2))
	v39, err := arr.Index(39).Int64()
	require.NoError(t, err)
	require.Equal(t, int64(390), v39)

	pObj := Parser{s: `{"a":1,"b":2}`, mode: parseModeEager}
	obj, errO := pObj.Parse()
	require.Zero(t, errO)
	heldA := obj.Get("a")
	heldB := obj.Get("b")
	for i := 0; i < 64; i++ {
		_, err := obj.Set("extra_"+strconv.Itoa(i), NewNumber(strconv.Itoa(i)))
		require.NoError(t, err)
	}
	require.Same(t, heldA, obj.Get("a"))
	require.Same(t, heldB, obj.Get("b"))
	require.NotNil(t, (*linkedPairs)(obj.p).index)
	v63, err := obj.Get("extra_63").Int64()
	require.NoError(t, err)
	require.Equal(t, int64(63), v63)

	// Verify Unset + Index + MarshalJSON on overflowed slab object.
	ok, err := obj.Unset("b")
	require.NoError(t, err)
	require.True(t, ok)
	require.Nil(t, obj.Get("b"))
	out, err := obj.MarshalJSON()
	require.NoError(t, err)
	require.Contains(t, string(out), `"extra_63":63`)
	require.NotContains(t, string(out), `"b":2`)
}

func TestEagerUnescapeArena(t *testing.T) {
	var sb strings.Builder
	sb.WriteByte('[')
	for i := 0; i < 200; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `{"k\n%d":"val\t%d\u4e2d"}`, i, i)
	}
	sb.WriteByte(']')
	src := sb.String()

	p := Parser{s: src, mode: parseModeEager}
	root, err := p.Parse()
	require.Zero(t, err)
	require.Equal(t, 200, root.len())
	for i := 0; i < 200; i++ {
		s, gerr := root.Index(i).Get(fmt.Sprintf("k\n%d", i)).StrictString()
		require.NoError(t, gerr)
		require.Equal(t, fmt.Sprintf("val\t%d中", i), s)
	}
	// Verify arena dramatically cuts allocations compared to 400 per-string allocations.
	allocs := testing.AllocsPerRun(5, func() {
		p2 := Parser{s: src, mode: parseModeEager}
		_, perr := p2.Parse()
		if perr != 0 {
			t.Fatal(perr)
		}
	})
	// 200 small exact objects + 1 root array + ~4 arena chunks << 600 allocs!
	require.Less(t, allocs, 260.0)
}

func TestEdgeCasesSharedErrorAndCompatUTF8Expansion(t *testing.T) {
	// 1. Failed _V_SHARED node must report syntax error via both Check() and Error(),
	//    and passing it to Set() must return that error instead of storing it.
	badShared := newRawNode(`{"b":1,,"c":2}`, types.V_OBJECT, true)
	_ = badShared.Get("b")
	require.False(t, badShared.Valid())
	require.Equal(t, V_ERROR, badShared.Type())
	require.Equal(t, V_ERROR, badShared.TypeSafe())
	require.Error(t, badShared.Check())
	require.NotEmpty(t, badShared.Error())

	obj := NewObject(nil)
	_, err := obj.Set("bad", badShared)
	require.Error(t, err)
	rawObj := NewRaw(`{"a":1}`)
	_, err = rawObj.Set("bad", badShared)
	require.Error(t, err)

	// 2. Escaped string containing invalid UTF-8 bytes (3x expansion under sonic_compat)
	//    near chunk boundary must never falsely fail with ERR_EOF.
	var sb strings.Builder
	sb.WriteByte('[')
	invalidChunk := `\n` + strings.Repeat("\xff", 400)
	for i := 0; i < 6; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteByte('"')
		sb.WriteString(invalidChunk)
		sb.WriteByte('"')
	}
	sb.WriteByte(']')
	p := Parser{s: sb.String(), mode: parseModeEager}
	arr, perr := p.Parse()
	require.Zero(t, perr)
	require.Equal(t, 6, arr.len())
	s0, serr := arr.Index(0).StrictString()
	require.NoError(t, serr)
	require.NotEmpty(t, s0)

	// 3. Scalar _V_SHARED nodes and mutation on NewRawConcurrentRead work cleanly.
	scInt := NewRawConcurrentRead(`42`)
	iv, err := scInt.Int64()
	require.NoError(t, err)
	require.Equal(t, int64(42), iv)

	scNull := NewRawConcurrentRead(`null`)
	_, err = scNull.Set("k", NewNumber("7"))
	require.NoError(t, err)
	kv, err := scNull.Get("k").Int64()
	require.NoError(t, err)
	require.Equal(t, int64(7), kv)
	out, err := scNull.MarshalJSON()
	require.NoError(t, err)
	require.Equal(t, `{"k":7}`, string(out))
}

func TestAuditSharedChildSyntaxErrorAndEncodeParity(t *testing.T) {
	// 1. After Load(), unmaterialized _V_SHARED nested containers with inner syntax errors
	//    must return an error on first Map/MapUseNumber/Array/ArrayUseNumber/Interface/InterfaceUseNumber
	//    conversion instead of being silently skipped.
	for _, tc := range []struct {
		doc   string
		isObj bool
	}{
		{`{"good":1,"bad":{"x":truX}}`, true},
		{`[10,{"x":truX},20]`, false},
	} {
		for mode := 0; mode < 4; mode++ {
			root, perr := NewParser(tc.doc).Parse()
			require.Zero(t, perr)
			require.NoError(t, root.Load())
			var err error
			switch mode {
			case 0:
				if tc.isObj {
					_, err = root.Map()
				} else {
					_, err = root.Array()
				}
			case 1:
				if tc.isObj {
					_, err = root.MapUseNumber()
				} else {
					_, err = root.ArrayUseNumber()
				}
			case 2:
				_, err = root.Interface()
			case 3:
				_, err = root.InterfaceUseNumber()
			}
			require.Error(t, err, "doc=%s mode=%d must propagate nested syntax error", tc.doc, mode)

			// Once materialized to V_ERROR, MarshalJSON must skip the dead slot cleanly without invalid JSON.
			encoded, merr := root.MarshalJSON()
			require.NoError(t, merr)
			if tc.isObj {
				require.Equal(t, `{"good":1}`, string(encoded))
			} else {
				require.Equal(t, `[10,20]`, string(encoded))
			}
		}
	}

	// 2. Recursive SortKeys(true) on a container holding a _V_SHARED null child promoted via Set.
	parent := NewObject([]Pair{
		NewPair("z", NewNumber("1")),
		NewPair("a", NewRawConcurrentRead("null")),
	})
	_, err := parent.Get("a").Set("b_key", NewNumber("2"))
	require.NoError(t, err)
	_, err = parent.Get("a").Set("a_key", NewNumber("1"))
	require.NoError(t, err)
	require.NoError(t, parent.SortKeys(true))
	b, err := parent.MarshalJSON()
	require.NoError(t, err)
	require.Equal(t, `{"a":{"a_key":1,"b_key":2},"z":1}`, string(b))
}

func TestAuditIteratorHasNextWithEmptyAndErrorSlots(t *testing.T) {
	// Trailing and interior empty Node{} slots must never cause HasNext() to return true when Next() returns false.
	arr := NewArray([]Node{Node{}, NewNumber("1"), Node{}, NewNumber("2"), Node{}})
	itA, err := arr.Values()
	require.NoError(t, err)
	var gotA []int64
	for itA.HasNext() {
		var v Node
		require.True(t, itA.Next(&v))
		n, nerr := v.Int64()
		require.NoError(t, nerr)
		gotA = append(gotA, n)
	}
	require.False(t, itA.HasNext())
	require.Equal(t, []int64{1, 2}, gotA)

	obj := NewObject([]Pair{
		NewPair("e0", Node{}),
		NewPair("k1", NewNumber("10")),
		NewPair("e1", Node{}),
		NewPair("k2", NewNumber("20")),
		NewPair("e2", Node{}),
	})
	itO, err := obj.Properties()
	require.NoError(t, err)
	var gotO []string
	for itO.HasNext() {
		var p Pair
		require.True(t, itO.Next(&p))
		gotO = append(gotO, p.Key)
	}
	require.False(t, itO.HasNext())
	require.Equal(t, []string{"k1", "k2"}, gotO)
}

func TestAuditTombstoneInvariantsAndCopyIsolation(t *testing.T) {
	// 1. NewObject with Node{} slot + Unset must keep PairAtLive / IndexPair exact.
	obj := NewObject([]Pair{
		NewPair("a", NewNumber("1")),
		NewPair("b", Node{}),
		NewPair("c", NewNumber("2")),
		NewPair("d", NewNumber("3")),
	})
	ok, err := obj.Unset("d")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "a", obj.IndexPair(0).Key)
	require.Equal(t, "c", obj.IndexPair(1).Key)
	require.Nil(t, obj.IndexPair(2))

	// 2. Overwriting existing slot with Set(k, Node{}) / SetByIndex(i, Node{}) + Unset.
	obj2 := NewObject([]Pair{
		NewPair("a", NewNumber("1")),
		NewPair("b", NewNumber("2")),
		NewPair("c", NewNumber("3")),
		NewPair("d", NewNumber("4")),
	})
	ex, err := obj2.Set("b", Node{})
	require.NoError(t, err)
	require.True(t, ex)
	ok, err = obj2.Unset("d")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "a", obj2.IndexPair(0).Key)
	require.Equal(t, "c", obj2.IndexPair(1).Key)
	require.Nil(t, obj2.IndexPair(2))

	// 3. Empty-string key "" Replace with tombstonePair + FromSlice clearing stale index.
	var lp linkedPairs
	pairs := make([]Pair, 35)
	pairs[0] = NewPair("", NewNumber("100"))
	for i := 1; i < 35; i++ {
		pairs[i] = NewPair("k"+strconv.Itoa(i), NewNumber(strconv.Itoa(i)))
	}
	lp.FromSlice(pairs)
	lp.BuildIndex()
	pEmpty, _ := lp.Get("")
	require.NotNil(t, pEmpty)
	lp.Replace(0, tombstonePair)
	pEmpty, _ = lp.Get("")
	require.Nil(t, pEmpty)

	lp.FromSlice([]Pair{NewPair("only", NewNumber("1"))})
	pOld, _ := lp.Get("k10")
	require.Nil(t, pOld)
	pOnly, _ := lp.Get("only")
	require.NotNil(t, pOnly)

	// 4. Child transitioning to V_ERROR after Unset must invalidate tombs fast path cleanly.
	lazyArr, perr := NewParser(`[10, {"bad": truX}, 20, 30, 40]`).Parse()
	require.Zero(t, perr)
	ok, err = lazyArr.UnsetByIndex(0)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = lazyArr.Array() // materializes {"bad": truX} -> V_ERROR in-place
	require.Error(t, err)
	v0, err := lazyArr.Index(0).Int64()
	require.NoError(t, err)
	require.Equal(t, int64(20), v0)
	v1, err := lazyArr.Index(1).Int64()
	require.NoError(t, err)
	require.Equal(t, int64(30), v1)
	v2, err := lazyArr.Index(2).Int64()
	require.NoError(t, err)
	require.Equal(t, int64(40), v2)

	// 5. Tombstoned *Node resurrected via Set must not cause visibleSlots to overrun Len().
	resArr := NewArray([]Node{NewNumber("1"), NewNull(), NewNumber("3")})
	heldPtr := resArr.Index(1)
	ok, err = resArr.UnsetByIndex(1)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = heldPtr.Set("resurrected", NewNumber("99"))
	require.NoError(t, err)
	l, err := resArr.Len()
	require.NoError(t, err)
	require.Equal(t, 2, l)
	vals, err := resArr.ArrayUseNumber()
	require.NoError(t, err)
	require.Len(t, vals, 2)

	// 6. Value-copy isolation on _V_SHARED nodes (both before and after materialization)
	//    and on Pop()-emptied objects followed by Set().
	shPre := NewRawConcurrentRead(`[1,2,3]`)
	cpPre := shPre
	require.NoError(t, shPre.Pop())
	preJSON, err := cpPre.MarshalJSON()
	require.NoError(t, err)
	require.Equal(t, `[1,2,3]`, string(preJSON))

	shPost := NewRawConcurrentRead(`[1,2,3]`)
	require.NoError(t, shPost.Load())
	cpPost := shPost
	require.NoError(t, shPost.Add(NewNumber("4")))
	postVals, err := cpPost.Array()
	require.NoError(t, err)
	require.Len(t, postVals, 3)

	popObj := NewObject([]Pair{NewPair("a", NewNumber("1")), NewPair("b", NewNumber("2"))})
	cpPop := popObj
	require.NoError(t, popObj.Pop())
	require.NoError(t, popObj.Pop())
	_, err = popObj.Set("new_key", NewNumber("9"))
	require.NoError(t, err)
	cpMap, err := cpPop.Map()
	require.NoError(t, err)
	require.Empty(t, cpMap)
}
