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
	"strings"
	"testing"
)

func TestValidateOneDefaultFastParityAndBounds(t *testing.T) {
	prefix := strings.Repeat(" ", 17)
	suffix := `,"trailing":[1,2,3]}`

	validInputs := []struct {
		name  string
		body  string
		depth int
	}{
		{"empty_obj", `{}`, 1},
		{"empty_arr", `[]`, 1},
		{"scalar_str", `"hello \"world\" \u0041"`, 0},
		{"scalar_long_str", `"` + strings.Repeat(`a\"b\/c`, 32) + `"`, 0},
		{"scalar_int", `1234567890`, 0},
		{"scalar_neg_float", `-123.456e+7`, 0},
		{"scalar_true", `true`, 0},
		{"scalar_false", `false`, 0},
		{"scalar_null", `null`, 0},
		{"leading_ws_obj", " \t\n\r {\"a\":[1,true,false,null,\"x\"]}", 2},
		{"cross_block_obj", `{"a":"` + strings.Repeat("x", 90) + `","b":` + strings.Repeat("1", 70) + `,"c":{"d":[1,2,3]}}`, 3},
		{"depth_63", strings.Repeat("[", 63) + "1" + strings.Repeat("]", 63), 63},
		{"depth_64", strings.Repeat("[", 64) + `{"k":"v"}`[:0] + "1" + strings.Repeat("]", 64), 64},
		{"depth_64_mixed", strings.Repeat(`{"a":[`, 32) + `1` + strings.Repeat(`]}`, 32), 64},
	}

	var refM Machine
	for _, tc := range validInputs {
		doc := prefix + tc.body + suffix
		startPos := len(prefix)

		// Compare against reference stepGeneral (batch cap 0 forces stepGeneral).
		refM.ResetValidateOne(false, 0, StrictMaxContainerDepth, startPos)
		refM.SetBatchCapForTest(0)
		want := refM.Step(doc, true)
		if want.Reason != StopDone {
			t.Fatalf("%s: reference stepGeneral failed: %+v", tc.name, want)
		}

		gotVS, gotCur, ok := ValidateOneDefaultFast(doc, startPos, StrictMaxContainerDepth, nil)
		if !ok || gotVS != want.ValueStart || gotCur != want.Consumed {
			t.Fatalf("%s: ValidateOneDefaultFast=(%d,%d,%v), want (%d,%d,true)",
				tc.name, gotVS, gotCur, ok, want.ValueStart, want.Consumed)
		}

		// Tight maxDepth == tc.depth must still succeed.
		gotVS, gotCur, ok = ValidateOneDefaultFast(doc, startPos, tc.depth, nil)
		if !ok || gotVS != want.ValueStart || gotCur != want.Consumed {
			t.Fatalf("%s (exact maxDepth=%d): got (%d,%d,%v), want (%d,%d,true)",
				tc.name, tc.depth, gotVS, gotCur, ok, want.ValueStart, want.Consumed)
		}

		// Tighter maxDepth == tc.depth-1 (for containers) must cleanly hand off (ok=false).
		if tc.depth > 0 {
			if _, _, ok := ValidateOneDefaultFast(doc, startPos, tc.depth-1, nil); ok {
				t.Fatalf("%s: expected ok=false when maxDepth=%d < depth=%d", tc.name, tc.depth-1, tc.depth)
			}
		}
	}

	// Depth > 64 must hand off cleanly (ok=false) without mutating diagnostics when resume==nil,
	// and resume from exact depth-64 offset with zero prefix rescan when resume!=nil.
	depth65 := `{"pad":"` + strings.Repeat("a", 32<<10) + `","deep":` + strings.Repeat("[", 65) + "1" + strings.Repeat("]", 65) + `}`
	ResetDiag()
	if _, _, ok := ValidateOneDefaultFast(depth65, 0, StrictMaxContainerDepth, nil); ok {
		t.Fatalf("depth=65 expected ok=false handoff")
	}
	if DiagEnabled {
		snap := ReadDiag()
		if snap.BatchCalls != 0 || snap.ValidateOneLexBytes != 0 || snap.ScanCompletes != 0 {
			t.Fatalf("handoff with resume==nil must not record diagnostics: %+v", snap)
		}
	}
	ResetDiag()
	var resume ValidateFastResume
	if _, _, ok := ValidateOneDefaultFast(depth65, 0, StrictMaxContainerDepth, &resume); ok {
		t.Fatalf("depth=65 with resume expected ok=false handoff")
	}
	if !resume.active || resume.depth != 64 || resume.cur < (32<<10) {
		t.Fatalf("unexpected depth=65 resume checkpoint: %+v", resume)
	}
	var m Machine
	res := m.ResumeValidateOne(depth65, 0, StrictMaxContainerDepth, 0, &resume)
	if res.Reason != StopDone || res.ValueStart != 0 || res.Consumed != len(depth65) {
		t.Fatalf("ResumeValidateOne(depth65) failed: %+v", res)
	}
	if DiagEnabled {
		snap := ReadDiag()
		if snap.ScanCompletes != 1 {
			t.Fatalf("depth65 expected ScanCompletes=1, got %+v", snap)
		}
		if snap.ValidateOneLexBytes > uint64(len(depth65))+1024 {
			t.Fatalf("depth65 rescanned prefix: ValidateOneLexBytes=%d len=%d", snap.ValidateOneLexBytes, len(depth65))
		}
	}

	// Peak Stat.MaxDepth visited before handoff must survive ResumeValidateOne
	// even when handoff happens at a shallower depth (e.g., peak 51, error at depth 1).
	peak51Err := `{"deep":` + strings.Repeat("[", 50) + `1` + strings.Repeat("]", 50) + `,"bad":}`
	var peakResume ValidateFastResume
	if _, _, ok := ValidateOneDefaultFast(peak51Err, 0, StrictMaxContainerDepth, &peakResume); ok {
		t.Fatalf("peak51Err expected ok=false handoff")
	}
	var peakM Machine
	peakRes := peakM.ResumeValidateOne(peak51Err, 0, StrictMaxContainerDepth, 0, &peakResume)
	var peakRef Machine
	peakRef.ResetValidateOne(false, 0, StrictMaxContainerDepth, 0)
	peakRefRes := peakRef.Step(peak51Err, true)
	if peakRes != peakRefRes || peakM.Stat.MaxDepth != peakRef.Stat.MaxDepth || peakM.Stat.MaxDepth != 51 {
		t.Fatalf("peak51Err resume mismatch: got=(%+v, maxDepth=%d) want=(%+v, maxDepth=%d)",
			peakRes, peakM.Stat.MaxDepth, peakRefRes, peakRef.Stat.MaxDepth)
	}

	// Reusing a ValidateFastResume whose previous call left active=true must clear
	// active on precondition early-return so ResumeValidateOne never replays stale state.
	if !peakResume.active {
		t.Fatal("expected peakResume.active == true before reuse")
	}
	if _, _, ok := ValidateOneDefaultFast("{}", 2, StrictMaxContainerDepth, &peakResume); ok {
		t.Fatal("expected precondition failure when startPos == len(src)")
	}
	if peakResume.active {
		t.Fatal("expected peakResume.active == false after precondition early return")
	}

	// Malformed, NUL, EOF, and invalid-argument cases must all return ok=false with zero diag pollution.
	invalidCases := []struct {
		name     string
		doc      string
		startPos int
		maxDepth int
	}{
		{"empty_input", "", 0, 16},
		{"start_at_len", "{}", 2, 16},
		{"neg_start", "{}", -1, 16},
		{"neg_maxdepth", "1", 0, -1},
		{"whitespace_only", "   \t\n", 0, 16},
		{"nul_byte", "  \x00{}", 0, 16},
		{"bad_token", "tru", 0, 16},
		{"bad_number_dot", "1.", 0, 16},
		{"bad_number_exp", "1e+", 0, 16},
		{"bad_number_leading_zero_in_obj", `{"a":01}`, 0, 16},
		{"unclosed_obj", `{"a":1`, 0, 16},
		{"unclosed_str", `{"a":"` + strings.Repeat("x", 150), 0, 16},
		{"trailing_comma", `{"a":1,}`, 0, 16},
		{"missing_colon", `{"a" 1}`, 0, 16},
	}
	for _, tc := range invalidCases {
		ResetDiag()
		if _, _, ok := ValidateOneDefaultFast(tc.doc, tc.startPos, tc.maxDepth, nil); ok {
			t.Fatalf("%s: expected ok=false", tc.name)
		}
		if DiagEnabled {
			snap := ReadDiag()
			if snap.BatchCalls != 0 || snap.ValidateOneLexBytes != 0 || snap.ScanCompletes != 0 {
				t.Fatalf("%s: failed fast path must not record diagnostics: %+v", tc.name, snap)
			}
		}
	}
}

func TestValidateOneDefaultFastZeroAlloc(t *testing.T) {
	doc := `{"meta":1,"target":{"hashtags":[],"symbols":[],"urls":[],"user_mentions":[],"nested":{"k":"v","n":[1,2,3]}},"tail":true}`
	start := strings.Index(doc, `"target":`) + len(`"target":`)
	wantEnd := strings.Index(doc, `,"tail"`)

	allocs := testing.AllocsPerRun(200, func() {
		var resume ValidateFastResume
		vs, end, ok := ValidateOneDefaultFast(doc, start, StrictMaxContainerDepth, &resume)
		if !ok || vs != start || end != wantEnd {
			t.Fatalf("unexpected result: (%d,%d,%v)", vs, end, ok)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op, got %v", allocs)
	}
}
