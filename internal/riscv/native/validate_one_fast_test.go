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

package native

import (
	"strings"
	"testing"

	"github.com/bytedance/sonic/internal/native/types"
	"github.com/bytedance/sonic/internal/riscv/jsonscan"
)

func TestValidateOneAtDepthFastPathAndFallbackParity(t *testing.T) {
	// Depth 64 stays on ValidateOneDefaultFast; depth 65 hands off to pooled Machine.
	for _, depth := range []int{1, 63, 64, 65, 80} {
		doc := strings.Repeat("[", depth) + `{"a":1,"b":"ok"}` + strings.Repeat("]", depth)
		for _, withSM := range []bool{false, true} {
			var sm types.StateMachine
			var mp *types.StateMachine
			if withSM {
				sm.Sp = 7 // ensure success resets Sp to 0
				mp = &sm
			}
			p := 0
			ret := ValidateOne(&doc, &p, mp, 0)
			if ret != 0 || p != len(doc) {
				t.Fatalf("depth=%d withSM=%v: got=(%d,%d), want=(0,%d)", depth, withSM, ret, p, len(doc))
			}
			if withSM && sm.Sp != 0 {
				t.Fatalf("depth=%d: expected sm.Sp=0 on success, got %d", depth, sm.Sp)
			}
		}
	}

	// Non-zero baseDepth parity against strict F_VALIDATE_STRING (pooled stepGeneral).
	for _, tc := range []struct {
		name      string
		doc       string
		baseDepth int
	}{
		{"ok_at_limit_scalar", `"abc"`, types.MAX_RECURSE},
		{"ok_one_below_limit", `[1]`, types.MAX_RECURSE - 1},
		{"overflow_at_limit_container", `[1]`, types.MAX_RECURSE},
		{"overflow_two_deep", `[[1]]`, types.MAX_RECURSE - 1},
		{"invalid_nested", `{"k":[1,]}`, 3},
		{"eof_nested", `{"k":[1`, 5},
		{"eof_first_key", `{"a`, 0},
		{"eof_second_key", `{"a":1,"b`, 0},
		{"eof_key_after_32k", `{"pad":"` + strings.Repeat("x", 32<<10) + `","b`, 0},
		{"deep_70_error_after_32k", `{"pad":"` + strings.Repeat("x", 32<<10) + `","d":` + strings.Repeat("[", 70) + `,}`, 0},
		{"deep_70_error_baseDepth2", `{"pad":"` + strings.Repeat("x", 32<<10) + `","d":` + strings.Repeat("[", 70) + `,}`, 2},
		{"nul_compat_eof", "  \x00{}", 2},
	} {
		pFast, pRef := 0, 0
		var smFast, smRef types.StateMachine
		got := ValidateOneAtDepth(&tc.doc, &pFast, &smFast, 0, tc.baseDepth)
		want := ValidateOneAtDepth(&tc.doc, &pRef, &smRef, types.F_VALIDATE_STRING, tc.baseDepth)
		if got != want || pFast != pRef || smFast.Sp != smRef.Sp {
			t.Fatalf("%s: fast=(ret=%d pos=%d sp=%d) want=(ret=%d pos=%d sp=%d)",
				tc.name, got, pFast, smFast.Sp, want, pRef, smRef.Sp)
		}
		for i := 0; i < smRef.Sp; i++ {
			if smFast.Vt[i] != smRef.Vt[i] {
				t.Fatalf("%s: Vt[%d]=%d, want %d", tc.name, i, smFast.Vt[i], smRef.Vt[i])
			}
		}
	}

	// Zero-allocation check on ValidateOne with both nil and non-nil StateMachine.
	doc := `{"hashtags":[],"symbols":[],"urls":[],"user_mentions":[],"extra":{"a":1,"b":"hello"}}`
	var sm types.StateMachine
	allocsNil := testing.AllocsPerRun(200, func() {
		p := 0
		if ret := ValidateOne(&doc, &p, nil, 0); ret != 0 || p != len(doc) {
			t.Fatalf("unexpected ValidateOne nil result: (%d,%d)", ret, p)
		}
	})
	allocsSM := testing.AllocsPerRun(200, func() {
		p := 0
		if ret := ValidateOne(&doc, &p, &sm, 0); ret != 0 || p != len(doc) || sm.Sp != 0 {
			t.Fatalf("unexpected ValidateOne sm result: (%d,%d,%d)", ret, p, sm.Sp)
		}
	})
	if allocsNil != 0 || allocsSM != 0 {
		t.Fatalf("expected 0 allocs/op, got nil=%v sm=%v", allocsNil, allocsSM)
	}

	// Under -tags=sonic_diag, a 32 KiB string prefix followed by 65-level nesting
	// must scan the document once (no 2x prefix rescan) and complete once.
	if jsonscan.DiagEnabled {
		longDeep := `{"pad":"` + strings.Repeat("a", 32<<10) + `","deep":` + strings.Repeat("[", 65) + "1" + strings.Repeat("]", 65) + `}`
		jsonscan.ResetDiag()
		p := 0
		if ret := ValidateOne(&longDeep, &p, nil, 0); ret != 0 || p != len(longDeep) {
			t.Fatalf("longDeep failed: (%d,%d)", ret, p)
		}
		snap := jsonscan.ReadDiag()
		if snap.ScanCompletes != 1 {
			t.Fatalf("longDeep expected ScanCompletes=1, got %+v", snap)
		}
		if snap.ValidateOneLexBytes > uint64(len(longDeep))+1024 {
			t.Fatalf("longDeep rescanned prefix: ValidateOneLexBytes=%d len=%d", snap.ValidateOneLexBytes, len(longDeep))
		}

		// Depth-64 unclosed 32 KiB string must hand off directly to stepGeneralMode
		// rather than re-entering stepDefaultValidateOnly for a second LexBatch pass.
		depth64Unclosed := strings.Repeat("[", 64) + `"` + strings.Repeat("a", 32<<10)
		jsonscan.ResetDiag()
		var smFast, smRef types.StateMachine
		pFast, pRef := 0, 0
		got := ValidateOne(&depth64Unclosed, &pFast, &smFast, 0)
		snap64 := jsonscan.ReadDiag()
		want := ValidateOne(&depth64Unclosed, &pRef, &smRef, types.F_VALIDATE_STRING)
		if got != -int(types.ERR_EOF) || got != want || pFast != pRef || smFast.Sp != smRef.Sp {
			t.Fatalf("depth64Unclosed parity mismatch: fast=(%d,%d,sp=%d) want=(%d,%d,sp=%d)",
				got, pFast, smFast.Sp, want, pRef, smRef.Sp)
		}
		if snap64.ValidateOneLexBytes > uint64(len(depth64Unclosed))+1024 {
			t.Fatalf("depth64Unclosed re-entered fast LexBatch loop: ValidateOneLexBytes=%d len=%d",
				snap64.ValidateOneLexBytes, len(depth64Unclosed))
		}
	}
}
