//go:build !sonic_compat && !sonic_witness && !sonic_diag && riscv64 && go1.21 && ((go1.26 && riscv64.rva22u64) || sonic_scalar)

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

package kernels

// LexWitnessEnabled is false in default release builds (!sonic_witness && !sonic_diag),
// ensuring zero producer classification, zero witness return value, and zero
// runtime/debug.ReadBuildInfo init overhead on the production hot path.
const LexWitnessEnabled = false
