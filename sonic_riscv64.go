//go:build riscv64 && go1.21 && !sonic_compat && ((go1.26 && riscv64.rva22u64) || sonic_scalar)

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
	"io"
	"reflect"

	"github.com/bytedance/sonic/decoder"
	"github.com/bytedance/sonic/encoder"
	"github.com/bytedance/sonic/internal/riscv/decoder/api"
	"github.com/bytedance/sonic/internal/riscv/encoder/alg"
	"github.com/bytedance/sonic/internal/riscv/rt"
	"github.com/bytedance/sonic/option"
)

const apiKind = UseSonicJSON

type frozenConfig struct {
	Config
	encoderOpts encoder.Options
	decoderOpts decoder.Options
}

// Froze convert the Config to API
func (cfg Config) Froze() API {
	api := &frozenConfig{Config: cfg}

	// configure encoder options:
	if cfg.EscapeHTML {
		api.encoderOpts |= encoder.EscapeHTML
	}
	if cfg.SortMapKeys {
		api.encoderOpts |= encoder.SortMapKeys
	}
	if cfg.CompactMarshaler {
		api.encoderOpts |= encoder.CompactMarshaler
	}
	if cfg.NoQuoteTextMarshaler {
		api.encoderOpts |= encoder.NoQuoteTextMarshaler
	}
	if cfg.NoNullSliceOrMap {
		api.encoderOpts |= encoder.NoNullSliceOrMap
	}
	if cfg.ValidateString {
		api.encoderOpts |= encoder.ValidateString
	}
	if cfg.NoValidateJSONMarshaler {
		api.encoderOpts |= encoder.NoValidateJSONMarshaler
	}
	if cfg.NoEncoderNewline {
		api.encoderOpts |= encoder.NoEncoderNewline
	}
	if cfg.EncodeNullForInfOrNan {
		api.encoderOpts |= encoder.EncodeNullForInfOrNan
	}
	if cfg.OnlyOmitNull {
		api.encoderOpts |= encoder.OnlyOmitNull
	}

	// configure decoder options:
	if cfg.NoValidateJSONSkip {
		api.decoderOpts |= decoder.OptionNoValidateJSON
	}
	if cfg.UseInt64 {
		api.decoderOpts |= decoder.OptionUseInt64
	}
	if cfg.UseNumber {
		api.decoderOpts |= decoder.OptionUseNumber
	}
	if cfg.UseUnicodeErrors {
		api.decoderOpts |= decoder.OptionUseUnicodeErrors
	}
	if cfg.DisallowUnknownFields {
		api.decoderOpts |= decoder.OptionDisableUnknown
	}
	if cfg.CopyString {
		api.decoderOpts |= decoder.OptionCopyString
	}
	if cfg.ValidateString {
		api.decoderOpts |= decoder.OptionValidateString
	}
	if cfg.CaseSensitive {
		api.decoderOpts |= decoder.OptionCaseSensitive
	}
	return api
}

// Marshal is implemented by sonic
func (cfg frozenConfig) Marshal(val interface{}) ([]byte, error) {
	return encoder.Encode(val, cfg.encoderOpts)
}

// MarshalToString is implemented by sonic
func (cfg frozenConfig) MarshalToString(val interface{}) (string, error) {
	buf, err := encoder.Encode(val, cfg.encoderOpts)
	return rt.Mem2Str(buf), err
}

// MarshalIndent is implemented by sonic
func (cfg frozenConfig) MarshalIndent(val interface{}, prefix, indent string) ([]byte, error) {
	return encoder.EncodeIndented(val, prefix, indent, cfg.encoderOpts)
}

// UnmarshalFromString is implemented by sonic
func (cfg frozenConfig) UnmarshalFromString(buf string, val interface{}) error {
	return api.UnmarshalString(buf, uint64(cfg.decoderOpts), val)
}

// Unmarshal is implemented by sonic
func (cfg frozenConfig) Unmarshal(buf []byte, val interface{}) error {
	return api.UnmarshalBytes(buf, cfg.CopyString, uint64(cfg.decoderOpts), val)
}

// NewEncoder is implemented by sonic
func (cfg frozenConfig) NewEncoder(writer io.Writer) Encoder {
	enc := encoder.NewStreamEncoder(writer)
	enc.Opts = cfg.encoderOpts
	return enc
}

// NewDecoder is implemented by sonic
func (cfg frozenConfig) NewDecoder(reader io.Reader) Decoder {
	dec := decoder.NewStreamDecoder(reader)
	dec.SetOptions(cfg.decoderOpts)
	return dec
}

// Valid is implemented by sonic
func (cfg frozenConfig) Valid(data []byte) bool {
	if cfg.ValidateString || cfg.UseUnicodeErrors {
		return alg.ValidStrictFullDoc(data, cfg.ValidateString, cfg.UseUnicodeErrors)
	}
	ok, _ := encoder.Valid(data)
	return ok
}

// Pretouch compiles vt's encoder/decoder type plans ahead-of-time to warm
// schema caches and reduce first-request latency.
//
// Opts are the compile options, for example, "option.WithCompileRecursiveDepth" is
// a compile option to set the depth of recursive compile for the nested struct type.
func Pretouch(vt reflect.Type, opts ...option.CompileOption) error {
	return PretouchMany([]reflect.Type{vt}, opts...)
}

// PretouchMany compiles encoder/decoder type plans for all vts ahead-of-time
// in a batch to warm schema caches and reduce first-request latency.
//
// Opts are the compile options, for example, "option.WithCompileRecursiveDepth" is
// a compile option to set the depth of recursive compile for the nested struct type.
func PretouchMany(vts []reflect.Type, opts ...option.CompileOption) error {
	if len(vts) == 0 {
		return nil
	}

	allVts := make([]reflect.Type, 0, len(vts)*2)
	for _, vt := range vts {
		allVts = append(allVts, vt)
		if vt.Kind() == reflect.Ptr {
			allVts = append(allVts, vt.Elem())
		} else {
			allVts = append(allVts, reflect.PtrTo(vt))
		}
	}

	if err := encoder.PretouchMany(allVts, opts...); err != nil {
		return err
	}
	return decoder.PretouchMany(allVts, opts...)
}

func init() {
	api.RegisterNoCopyRawMessageType(reflect.TypeOf(NoCopyRawMessage(nil)))
}
