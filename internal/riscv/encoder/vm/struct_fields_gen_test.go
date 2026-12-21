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

package vm_test

import (
	"os/exec"
	"testing"
)

func TestStructFieldsGenInSync(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping codegen check in -short mode")
	}
	cmd := exec.Command("go", "run", "gen_struct_fields.go", "-check")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("struct_fields_gen.go out of sync: %v\n%s", err, string(out))
	}
}
