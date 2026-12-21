//go:build !sonic_compat && riscv64 && go1.21 && ((go1.26 && riscv64.rva22u64) || sonic_scalar)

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
	"errors"
	"reflect"
	"strconv"

	"github.com/bytedance/sonic/internal/native/types"
)

/** Decoder Error Helpers **/

var stackOverflow = &json.UnsupportedValueError{
	Str:   "Value nesting too deep",
	Value: reflect.ValueOf("..."),
}

func error_type(vt reflect.Type) error {
	return &json.UnmarshalTypeError{Type: vt}
}

// bindingMismatch carries record-relative coordinates until the public decode
// entry point attaches the source. A callback may itself return MismatchTypeError.
type bindingMismatch MismatchTypeError

func (m bindingMismatch) Error() string { return MismatchTypeError(m).Error() }

// Native scalar conversions report their built-in type on mismatch.
// Machine-sized integers use 64-bit conversions.
var scalarMismatchTypes = [...]reflect.Type{
	reflect.Bool:    boolType,
	reflect.Int:     int64Type,
	reflect.Int8:    int8Type,
	reflect.Int16:   int16Type,
	reflect.Int32:   int32Type,
	reflect.Int64:   int64Type,
	reflect.Uint:    uint64Type,
	reflect.Uint8:   uint8Type,
	reflect.Uint16:  uint16Type,
	reflect.Uint32:  uint32Type,
	reflect.Uint64:  uint64Type,
	reflect.Uintptr: uint64Type,
	reflect.Float32: float32Type,
	reflect.Float64: float64Type,
}

func newBindingMismatch(pos int, isString bool, src string, typ reflect.Type) bindingMismatch {
	if isString {
		pos-- // string nodes store the start of the contents
	}
	if kind := typ.Kind(); kind >= reflect.Bool && kind <= reflect.Float64 {
		typ = scalarMismatchTypes[kind]
	}
	return bindingMismatch{Pos: pos, Src: src, Type: typ}
}

func error_mismatch(node Node, ctx *context, typ reflect.Type) error {
	return newBindingMismatch(node.Position(), node.IsStr(), ctx.Doc.Json, typ)
}

func (node Node) unmatched(typ reflect.Type) error {
	return newBindingMismatch(node.Position(), node.IsStr(), "", typ)
}

// An untyped number reaches float conversion after the scanner has validated its
// complete token. Range errors point just past that token.
func anyFloatOverflow(end int) error {
	return localSyntaxError{Pos: end, Code: types.ERR_FLOAT_INFINITY}
}

func (node Node) anyNumberError(fallback reflect.Type) error {
	if node.IsRawNumber() {
		return anyFloatOverflow(node.Position() + int(node.ptr.val))
	}
	return node.unmatched(fallback)
}

func error_field(name string) error {
	return errors.New("json: unknown field " + strconv.Quote(name))
}

func error_value(value string, vtype reflect.Type) error {
	return &json.UnmarshalTypeError{
		Type:  vtype,
		Value: value,
	}
}

// localSyntaxError holds scanner coordinates before they are rebased to the
// caller's input. Public SyntaxError values returned by a callback bypass this step.
type localSyntaxError SyntaxError

func (e localSyntaxError) Error() string { return SyntaxError(e).Error() }

func error_syntax(pos int, src string, msg string) error {
	return localSyntaxError{
		Pos: pos,
		Src: src,
		Msg: msg,
	}
}

func error_unsuppoted(typ reflect.Type) error {
	return &json.UnsupportedTypeError{
		Type: typ,
	}
}
