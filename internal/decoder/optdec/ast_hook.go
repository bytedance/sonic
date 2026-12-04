/*
 * Copyright 2021 ByteDance Inc.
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
	"encoding/json"

	"github.com/bytedance/sonic/internal/decoder/consts"
)

// DecodeGeneric decodes one json value from s into a generic
// interface{}/[]interface{}/map[string]interface{} value. It backs the ast
// package's raw-node Interface() fast path; ok=false on any error lets the
// caller fall back to its canonical (error-exact) path.
func DecodeGeneric(s string, useNumber bool) (interface{}, bool) {
	var v interface{}
	pos := 0
	// always decode with OptionUseNumber so every number keeps its exact
	// source text as a json.Number: the KUint/KSint classification drops the
	// sign of integer zero ("-0" parses to KSint(0), then float64(0) is +0),
	// while json.Number("-0").Float64() keeps the negative zero, matching the
	// ast package's canonical path and encoding/json. Callers without the
	// useNumber contract get the json.Number values folded back into float64
	// below, so the returned value only contains json.Number when useNumber.
	f := uint64(consts.OptionUseNumber)
	if err := Decode(&s, &pos, f, &v); err != nil {
		return nil, false
	}
	// reject trailing content beyond one json value (whitespace allowed), so
	// inputs like `{"a":1} garbage` fall back to the caller's canonical path
	// instead of being silently accepted (fail-open).
	for ; pos < len(s); pos++ {
		switch s[pos] {
		case ' ', '\t', '\n', '\r':
		default:
			return nil, false
		}
	}
	// without OptionUseNumber the caller's contract is that all numbers are
	// float64; normalize the whole tree back to float64 and bail out on
	// values that cannot be represented, letting the caller fall back.
	if !useNumber {
		var ok bool
		if v, ok = numbersToFloat64(v); !ok {
			return nil, false
		}
	}
	return v, true
}

// numbersToFloat64 converts every json.Number inside a decoded generic tree
// to float64 in place, reporting false if any conversion fails.
func numbersToFloat64(v interface{}) (interface{}, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return nil, false
		}
		return f, true
	case map[string]interface{}:
		for k, e := range x {
			n, ok := numbersToFloat64(e)
			if !ok {
				return nil, false
			}
			x[k] = n
		}
		return x, true
	case []interface{}:
		for i := range x {
			n, ok := numbersToFloat64(x[i])
			if !ok {
				return nil, false
			}
			x[i] = n
		}
		return x, true
	default:
		return v, true
	}
}
