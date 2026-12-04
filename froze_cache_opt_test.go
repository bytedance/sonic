//go:build (amd64 && go1.17 && !go1.27) || (arm64 && go1.20 && !go1.27)
// +build amd64,go1.17,!go1.27 arm64,go1.20,!go1.27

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

package sonic

// These tests run only where the Froze() sync.Map cache exists (same build
// constraint as sonic.go): identical Configs must reuse the cached frozen
// API, including concurrently.

import (
	"sync"
	"testing"
)

func TestFrozeCacheReuse(t *testing.T) {
	cfg := Config{EscapeHTML: true, SortMapKeys: true}
	api1 := cfg.Froze()
	api2 := cfg.Froze()
	if api1 != api2 {
		t.Fatalf("same Config must reuse the cached frozen API")
	}
}

func TestFrozeCacheConcurrentReuse(t *testing.T) {
	cfg := Config{EscapeHTML: true}
	want := cfg.Froze() // warm the cache
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				if got := cfg.Froze(); got != want {
					t.Errorf("concurrent Froze returned a different API")
					return
				}
			}
		}()
	}
	wg.Wait()
}
