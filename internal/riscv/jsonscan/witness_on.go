//go:build riscv64 && (sonic_witness || sonic_diag) && go1.21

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

// WitnessEnabled is true under -tags=sonic_witness or -tags=sonic_diag.
const WitnessEnabled = true

type lexWitnessState struct {
	producerMask LexProducerMask
}

func (w *lexWitnessState) reset() {
	w.producerMask = 0
}

func (w *lexWitnessState) observedMask() LexProducerMask {
	return w.producerMask
}

func (b *blockBatchState) fillLexBatch(src string, pos int, dst []types.LexBlockMask, flags types.LexFlags, carry *types.LexBlockCarry, forceScalar bool) types.LexBatchOut {
	out, family := kernLexBatchObserved(src, pos, dst, flags, carry, forceScalar)
	b.witness.producerMask |= LexProducerBit(family)
	return out
}

func fillLexBatchOpt(b *blockBatchState, src string, pos int, dst []types.LexBlockMask, flags types.LexFlags, carry *types.LexBlockCarry, forceScalar bool) types.LexBatchOut {
	out, family := kernLexBatchObserved(src, pos, dst, flags, carry, forceScalar)
	if b != nil {
		b.witness.producerMask |= LexProducerBit(family)
	}
	return out
}
