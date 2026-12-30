// Copyright 2026 CloudWeGo Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package issue_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bytedance/sonic"
)

func TestIssue1049(t *testing.T) {
	const malformed = `{"model":"m",,"usage":{}}`
	var accepted int64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20000; j++ {
				if sonic.Valid([]byte(malformed)) {
					atomic.AddInt64(&accepted, 1)
				}
			}
		}()
	}
	wg.Wait()
	if accepted != 0 {
		t.Fatalf("sonic.Valid accepted malformed JSON %d times", accepted)
	}
}
