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
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeNullElement(t *testing.T) {
	type namedInt int64
	type namedByte uint8
	type namedString string
	type nested struct {
		Tags  []string
		Attr  map[string]string
		IDs   [][]int64
		Bytes map[string][]byte
	}

	numbers := []interface{}{
		[]int8{}, []int16{}, []int32{}, []int64{}, []int{}, []namedInt{},
		[]uint8{}, []uint16{}, []uint32{}, []uint64{}, []uint{}, []uintptr{}, []namedByte{},
		[]float32{}, []float64{}, []json.Number{}, [3]int{}, [3]uint8{},
	}
	strs := []interface{}{[]string{}, []namedString{}, [3]string{}}
	maps := []interface{}{map[string]string{}, map[string]namedString{}, map[int]string{}}

	// old is decoded into the value first, to check what happens to existing elements.
	cases := []struct {
		types    []interface{}
		old, new string
	}{
		{numbers, `null`, `[1,null,3]`},
		{numbers, `null`, `[null]`},
		{numbers, `null`, `[null,null,3]`},
		{numbers, `[7,8,9]`, `[1,null,3]`},
		{numbers, `[7,8,9]`, `[null,2]`},
		{numbers, `[7]`, `[null,null,3]`},
		{strs, `null`, `["a",null,"\n"]`},
		{strs, `null`, `[null]`},
		{strs, `["x","y","z"]`, `["a",null,"c"]`},
		{strs, `["x"]`, `[null,null,"c"]`},
		{[]interface{}{[]bool{}}, `[true,true]`, `[false,null,true]`},
		{maps, `null`, `{"1":"a","2":null,"3":"c"}`},
		{maps, `{"1":"x"}`, `{"2":null}`},
		{[]interface{}{map[string]string{}}, `{"1":"x","2":"y"}`, `{"1":null}`},
		{[]interface{}{map[string]string{}}, `null`, `{"1":"x","1":null}`},
		{[]interface{}{map[string]int{}, map[string]float64{}}, `null`, `{"1":1,"2":null}`},
		{[]interface{}{nested{}}, `null`, `{"Tags":["a",null],"Attr":{"k":null},"IDs":[[1,null],null],"Bytes":{"k":[1,null],"n":null}}`},
	}
	for _, c := range cases {
		for _, typ := range c.types {
			vt := reflect.TypeOf(typ)
			t.Run(vt.String()+c.old+c.new, func(t *testing.T) {
				got, want := reflect.New(vt).Interface(), reflect.New(vt).Interface()
				require.NoError(t, json.Unmarshal([]byte(c.old), got))
				require.NoError(t, json.Unmarshal([]byte(c.old), want))

				pos := 0
				require.NoError(t, Decode(&c.new, &pos, 0, got))
				require.NoError(t, json.Unmarshal([]byte(c.new), want))
				require.Equal(t, want, got)
			})
		}
	}
}

func TestDecodeMismatchAfterNullElement(t *testing.T) {
	cases := []struct {
		json string
		pos  int
		vals []interface{}
	}{
		{`[null,true]`, 6, []interface{}{
			new([]int32), new([]int64), new([]uint32), new([]uint64), new([]string),
		}},
		{`[null,true]`, 0, []interface{}{new([]byte)}}, // []byte reports the position of the list
		{`{"a":null,"b":true}`, 14, []interface{}{new(map[string]string)}},
	}
	for _, c := range cases {
		for _, val := range c.vals {
			pos := 0
			err := Decode(&c.json, &pos, 0, val)
			require.IsType(t, &MismatchTypeError{}, err, "%T", val)
			require.Equal(t, c.pos, err.(*MismatchTypeError).Pos, "%T", val)
		}
	}
}
