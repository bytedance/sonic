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

// These tests pin Config.Froze() behavior on every build (the sync.Map cache
// itself only exists on the native build, see froze_cache_opt_test.go):
// different Configs stay isolated, and concurrent Froze()/use is safe.

import (
	"sync"
	"testing"
)

func TestFrozeConfigIsolation(t *testing.T) {
	html := Config{EscapeHTML: true}.Froze()
	noHTML := Config{}.Froze()
	out1, err := html.Marshal("<a>&")
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	out2, err := noHTML.Marshal("<a>&")
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(out1) == string(out2) {
		t.Fatalf("EscapeHTML config leaked between frozen APIs: %s == %s", out1, out2)
	}
}

func TestFrozeConcurrent(t *testing.T) {
	cfgs := []Config{{}, {EscapeHTML: true}, {SortMapKeys: true}, {CompactMarshaler: true}}
	var wg sync.WaitGroup
	for _, cfg := range cfgs {
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func(cfg Config) {
				defer wg.Done()
				for i := 0; i < 100; i++ {
					api := cfg.Froze()
					if _, err := api.Marshal(map[string]int{"a": 1}); err != nil {
						t.Errorf("Marshal: %v", err)
						return
					}
				}
			}(cfg)
		}
	}
	wg.Wait()
}
