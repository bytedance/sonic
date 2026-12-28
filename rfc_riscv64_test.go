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

package sonic_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/stretchr/testify/assert"
)

func TestUnescapedCharInString(t *testing.T) {
	var data = "\"" + "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0A\x0B\x0C\x0D\x0E\x0F\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1A\x1B\x1C\x1D\x1E\x1F" + "\""

	t.Run("Default", func(t *testing.T) {
		var sonicv, jsonv string
		sonice := sonic.Unmarshal([]byte(data), &sonicv)
		assert.NoError(t, sonice)
		assert.Equal(t, sonicv, data[1:len(data)-1])

		jsone := json.Unmarshal([]byte(data), &jsonv)
		assert.True(t, strings.Contains(jsone.Error(), ("invalid char")))
		assert.Equal(t, jsonv, "")
	})

	t.Run("ValidateString", func(t *testing.T) {
		var sonicv, jsonv string
		api := sonic.Config{
			ValidateString: true,
		}.Froze()
		sonice := api.Unmarshal([]byte(data), &sonicv)
		assert.Error(t, sonice)
		assert.Equal(t, sonicv, "")

		jsone := json.Unmarshal([]byte(data), &jsonv)
		assert.True(t, strings.Contains(jsone.Error(), ("invalid char")))
		assert.Equal(t, jsonv, "")
	})
}
