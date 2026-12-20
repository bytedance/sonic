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

package sonic

import (
	"testing"

	"github.com/bytedance/sonic/internal/envs"
	"github.com/stretchr/testify/require"
)

func TestValid(t *testing.T) {
	require.False(t, Valid(nil))

	testCase := []struct {
		data     string
		expected bool
	}{
		{``, false},
		{`s`, false},
		{`{`, false},
		{`[`, false},
		{`[1,2`, false},
		{`{"so":nic"}`, false},

		{`null`, true},
		{`""`, true},
		{`1`, true},
		{`"sonic"`, true},
		{`{}`, true},
		{`[]`, true},
		{`[1,2]`, true},
		{`{"so":"nic"}`, true},
	}
	for _, tc := range testCase {
		require.Equal(t, tc.expected, Valid([]byte(tc.data)), tc.data)
	}
}

func TestConfigUseUnicodeErrors(t *testing.T) {
	if APIKind == UseStdJSON {
		t.Skip("UseUnicodeErrors is not supported by encoding/json fallback")
	}
	if envs.UseOptDec {
		t.Skip("UseUnicodeErrors is not supported by OptDec")
	}

	var got string
	err := Config{UseUnicodeErrors: true}.Froze().UnmarshalFromString(`"\ud800"`, &got)
	require.Error(t, err)
}

func TestIdent(t *testing.T) {
	foo := struct {
		Name string
		Age  int
	}{
		Name: "sonic",
		Age:  20,
	}

	out, err := MarshalIndent(&foo, "", "  ")
	require.Nil(t, err)
	require.Equal(t, `{
  "Name": "sonic",
  "Age": 20
}`, string(out))
}

func TestDecodeBase64Bounds(t *testing.T) {
	// A trailing group of three characters such as "QQ=" decodes to one byte
	// more than StdEncoding.DecodedLen counts, so the destination was a whole
	// group short: the value came back with len > cap, and a one-byte result
	// landed on the zero-size allocation shared by the whole process, which
	// made separately decoded values alias each other.
	for _, data := range []string{`"QQ="`, `"QUJDQQ="`, `"QUJDQUJDQQ="`} {
		var v []byte
		// base64x accepts the unpadded tail where encoding/base64 rejects it,
		// so either answer is acceptable here.
		if err := Unmarshal([]byte(data), &v); err == nil {
			require.LessOrEqual(t, len(v), cap(v), data)
		}
	}

	var first, second []byte
	if err := Unmarshal([]byte(`"QQ="`), &first); err == nil {
		require.NoError(t, Unmarshal([]byte(`"Qg="`), &second))
		require.Equal(t, []byte("A"), first)
		require.Equal(t, []byte("B"), second)
	}

	var obj struct {
		B []byte `json:"b"`
	}
	if err := Unmarshal([]byte(`{"b":"QUJDQQ="}`), &obj); err == nil {
		require.LessOrEqual(t, len(obj.B), cap(obj.B))
		require.Equal(t, []byte("ABCA"), obj.B)
	}
}
