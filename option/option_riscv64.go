//go:build riscv64 && go1.21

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

package option

var (
	// DefaultDecoderBufferSize is the initial buffer size of StreamDecoder
	DefaultDecoderBufferSize uint = 4 * 1024

	// DefaultEncoderBufferSize is the initial buffer size of Encoder
	DefaultEncoderBufferSize uint = 4 * 1024

	// DefaultAstBufferSize is the initial buffer size of ast.Node.MarshalJSON()
	DefaultAstBufferSize uint = 4 * 1024

	// LimitBufferSize indicates the max pool buffer size, in case of OOM.
	// See issue https://github.com/bytedance/sonic/issues/614
	LimitBufferSize uint = 1024 * 1024
)

// CompileOptions includes all options for encoder or decoder compiler.
type CompileOptions struct {
	// the maximum depth for compilation inline
	MaxInlineDepth int

	// the loop times for recursively pretouch
	RecursiveDepth int

	// EncOnlyOmitNull precompiles the OnlyOmitNull encoder plan cache during Pretouch
	// without changing the runtime behavior of default encoding calls.
	//
	// Behavioral migration note: select OnlyOmitNull at encode time via explicit
	// sonic.Config{OnlyOmitNull: true}.Froze() or encoder.OnlyOmitNull.
	//
	// Deprecated: Warm and invoke via explicit sonic.Config{OnlyOmitNull: true} or encoder.OnlyOmitNull.
	EncOnlyOmitNull bool
}

var (
	// DefaultMaxInlineDepth(16) is the single explicit default inline depth for both
	// encoder and decoder plans; deeper nested structs recurse cleanly on demand.
	DefaultMaxInlineDepth = 16

	// Default value(1) means `Pretouch()` will be recursively executed once,
	// if any nested struct is left (depth exceeds MaxInlineDepth)
	DefaultRecursiveDepth = 1
)

// DefaultCompileOptions set default compile options.
func DefaultCompileOptions() CompileOptions {
	return CompileOptions{
		RecursiveDepth: DefaultRecursiveDepth,
		MaxInlineDepth: DefaultMaxInlineDepth,
	}
}

// CompileOption is a function used to change DefaultCompileOptions.
type CompileOption func(o *CompileOptions)

// WithCompileRecursiveDepth sets the loop times of recursive pretouch
// in both decoder and encoder,
// for both concrete type and its pointer type.
//
// For deep nested struct (depth exceeds MaxInlineDepth),
// try to set more loops to completely compile,
// thus avoid on-demand type compilation latency on first hit.
func WithCompileRecursiveDepth(loop int) CompileOption {
	return func(o *CompileOptions) {
		if loop < 0 {
			panic("loop must be >= 0")
		}
		o.RecursiveDepth = loop
	}
}

// WithCompileMaxInlineDepth sets the max depth of inline compile
// in decoder and encoder.
//
// For large nested struct, try to set smaller depth to reduce compiling time.
func WithCompileMaxInlineDepth(depth int) CompileOption {
	return func(o *CompileOptions) {
		if depth <= 0 {
			panic("depth must be > 0")
		}
		o.MaxInlineDepth = depth
	}
}

// WithCompileEncOnlyOmitNull precompiles the OnlyOmitNull encoder plan cache during Pretouch.
// It does not implicitly alter subsequent default-mode Marshal/Encode calls; callers must pass
// encoder.OnlyOmitNull or use sonic.Config{OnlyOmitNull: true}.Froze() at runtime.
//
// Deprecated: Prefer explicit sonic.Config{OnlyOmitNull: true} or encoder.OnlyOmitNull.
func WithCompileEncOnlyOmitNull(omit bool) CompileOption {
	return func(o *CompileOptions) {
		o.EncOnlyOmitNull = omit
	}
}
