//go:build !sonic_compat && riscv64 && go1.21 && ((go1.26 && riscv64.rva22u64) || sonic_scalar)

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

package optdec

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

// A read-only lexer can inspect tokens ahead of the grammar, but accepting a
// token is still the parser's decision. Wrong-context tokens consume only the
// first nonspace byte; rejected or ignored escaped strings must not be decoded,
// and malformed tokens never publish half-formed nodes or depend on tape growth.
func TestCParityHybridLookaheadOracle(t *testing.T) {
	corpus := []string{
		`[1 234]`, `{"a" "long"}`, `{12345:0}`, `[1 true]`,
		`[1 "\u00xx"]`, `{"a" "\u0041"}`, `{12345:"\n"}`,
		`{"a":0 "\u0041"}`, `0 "\u0041"`, `true "\n"`,
		`[] "\u0041"`, `"root" ["\u0041"]`,
		"[\"a\\n\",\"\x01\"]", "[\"a\",\"\x01\\n\"]",
		"[\"a\\n\",\"\x01\\u00xx\"]", "[\"a\\n\",1e2,\"\x01\"]",
		"[\"a\\n\",[],\"\x01\"]", `[7,-x]`, `[1.25,1e+]`,
	}
	// The array opener plus n (number, comma) pairs positions the next token
	// on either side of a 32-token refill. An initial empty array shifts its
	// parity so the next token can also land exactly at the refill boundary.
	for _, n := range []int{14, 15, 16, 30, 31, 32} {
		prefix := "[" + strings.Repeat("0,", n)
		corpus = append(corpus, prefix+`"plain"]`, prefix+`"x\n"]`,
			prefix+`0 "x\u0041"]`, prefix+`1.25]`, prefix+`truX]`)
	}
	for _, n := range []int{13, 14, 15} {
		prefix := "[[]," + strings.Repeat("0,", n)
		corpus = append(corpus, prefix+`"x\n"]`, prefix+`0 234]`,
			prefix+`"unterminated`, prefix+"\"\x01\\n\"]")
	}
	type record struct {
		Case         int
		Source       []byte
		Options      uint64
		Eface        bool
		Capacity     int
		Code         ErrorCode
		Pos          int
		Depth        uint64
		Parent       int64
		Stat         [7]uint32
		Tape         [][2]uint64
		Decoded      []byte
		OptionsAfter uint64
	}
	hash := sha256.New()
	var writer io.Writer = hash
	if path := os.Getenv("SONIC_CPARITY_HYBRID_DUMP"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		writer = io.MultiWriter(hash, f)
	}
	enc := json.NewEncoder(writer)
	records := 0
	for i, src := range corpus {
		for _, options := range []uint64{0, uint64(OptionUseNumber | OptionCopyString), uint64(OptionValidateString | OptionUseUnicodeErrors)} {
			for _, eface := range []bool{false, true} {
				var baseRec record
				hasBase := false
				for _, capacity := range []int{1, 2, 8, len(src) + 8} {
					p := newParser(src, 0, options)
					original := p.nodes
					p.nodes = make([]node, capacity)
					p.nbuf.init(p.nodes)
					p.isEface = eface
					code := p.parse()
					used := p.nbuf.nlen
					if used < 0 || used > len(p.nodes) {
						t.Fatalf("case=%d capacity=%d invalid tape size %d", i, capacity, used)
					}
					tape := make([][2]uint64, used)
					for j, n := range p.nodes[:used] {
						if kind := n.typ & TypeMask; kind == KNull || kind == KTrue || kind == KFalse {
							n.val = 0
						}
						tape[j] = [2]uint64{n.typ, n.val}
					}
					if string(p.JsonBytes()[:len(p.Json)]) != p.Json {
						t.Fatalf("case=%d capacity=%d source buffer mutated under read-only contract", i, capacity)
					}
					unescSnap := append([]byte(nil), p.unesc...)
					stat := p.nbuf.stat
					r := record{i, []byte(src), options, eface, capacity, code, p.Pos(), p.nbuf.depth, p.nbuf.parent,
						[7]uint32{stat.object, stat.array, stat.str, stat.number, stat.array_elems, stat.object_keys, stat.max_depth},
						tape, unescSnap, p.options}
					if !hasBase {
						baseRec = r
						hasBase = true
					} else if r.Code != baseRec.Code || r.Pos != baseRec.Pos || r.Stat != baseRec.Stat || len(r.Tape) != len(baseRec.Tape) || string(r.Decoded) != string(baseRec.Decoded) {
						t.Fatalf("case=%d capacity invariance violated at cap=%d vs %d: got=(%d,%d,%v,len=%d) want=(%d,%d,%v,len=%d)",
							i, capacity, baseRec.Capacity, r.Code, r.Pos, r.Stat, len(r.Tape), baseRec.Code, baseRec.Pos, baseRec.Stat, len(baseRec.Tape))
					}
					if err := enc.Encode(r); err != nil {
						t.Fatal(err)
					}
					records++
					p.backup = nil
					p.nodes = original
					p.free()
				}
			}
		}
	}
	got := fmt.Sprintf("%x", hash.Sum(nil))
	t.Logf("hybrid lookahead oracle: inputs=%d records=%d sha256=%s", len(corpus), records, got)
	// Shared jsonscan.Machine + LexBatch lookahead digest:
	//   - Structural errors precede deferred lexical faults in later tokens
	//   - True bounded EOF on unclosed strings without sentinel-padding overrun
	//   - Capacity-invariant across cap=1..len+8 and bit-identical across all ISAs and scalar.
	const want = "b59a70ce1d533ca91527cf4538737890a3547afc92b21b0746ab3ea30232f3fd"
	if want != "" && got != want {
		t.Fatalf("C lookahead oracle mismatch: got %s want %s (set SONIC_CPARITY_HYBRID_DUMP for records)", got, want)
	}
}
