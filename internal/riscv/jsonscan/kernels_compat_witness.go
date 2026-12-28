//go:build (sonic_witness || sonic_diag) && riscv64 && go1.21 && (sonic_compat || (!(go1.26 && riscv64.rva22u64) && !sonic_scalar))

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

import "github.com/bytedance/sonic/internal/native/types"

func kernLexBatchObserved(src string, pos int, dst []types.LexBlockMask, flags types.LexFlags, carry *types.LexBlockCarry, forceScalar bool) (types.LexBatchOut, types.LexProducer) {
	out := types.LexBatchScalar(src, pos, dst, flags, carry)
	if out.BlocksProduced == 0 && out.BytesScanned == 0 {
		return out, types.LexProducerNone
	}
	if forceScalar {
		return out, types.LexProducerGoScalarForced
	}
	return out, types.LexProducerGoScalarCompat
}

func expectedDispatchedLexFamily(forceScalar bool) types.LexProducer {
	if forceScalar {
		return types.LexProducerGoScalarForced
	}
	return types.LexProducerGoScalarCompat
}
