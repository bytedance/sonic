//go:build (!amd64 && !arm64) || go1.27 || !go1.17 || (arm64 && !go1.20)
// +build !amd64,!arm64 go1.27 !go1.17 arm64,!go1.20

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

package ast

// fastGeneric is the fallback for platforms where the optdec fast path is
// unavailable (matching the api_compat.go build constraint). It always
// reports ok=false so Interface()/InterfaceUseNumber() use their canonical
// (error-exact) path, and this package never references internal/native.
func (self *Node) fastGeneric(useNumber bool) (interface{}, bool) {
	_ = useNumber
	return nil, false
}
