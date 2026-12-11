//go:build arm64
// +build arm64

/*
 * Copyright 2025 Huawei Technologies Co., Ltd.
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

package native

import (
	"os"
	"testing"
)

// TestSveDefaultNeon asserts the default selection: without an explicit
// opt-in, fixed-width SVE must never be selected, regardless of the CPU.
func TestSveDefaultNeon(t *testing.T) {
	if os.Getenv("SONIC_USE_SVE_WRAPGOC") != "" || os.Getenv("SONIC_USE_SVE_LINKNAME") != "" {
		t.Skip("SVE environment override is set")
	}
	if sveInitMode != sveModeNeon {
		t.Fatalf("init recorded mode %v, want NEON", sveInitMode)
	}
	if UseSveWrapgoc || UseSveLinkname {
		t.Fatalf("expected NEON by default, got wrapgoc=%v linkname=%v",
			UseSveWrapgoc, UseSveLinkname)
	}
}

// TestSveInitMatchesSelection verifies the wiring between the init-time
// selection and the installed implementation. It asserts the capability and
// mode snapshots recorded by init rather than re-probing, because the probe
// reads per-thread state and testing runs on its own goroutine. A denied
// executable mapping is a valid outcome for the opt-in wrapgoc path, so it is
// accepted as long as init recorded the fallback and stayed on NEON.
func TestSveInitMatchesSelection(t *testing.T) {
	wrap := os.Getenv("SONIC_USE_SVE_WRAPGOC")
	link := os.Getenv("SONIC_USE_SVE_LINKNAME")
	if wrap == "" && link == "" {
		t.Skip("SVE is opt-in; set SONIC_USE_SVE_WRAPGOC or SONIC_USE_SVE_LINKNAME to test init selection")
	}
	want := selectSveMode(sveInitCapable, wrap, link)
	if sveInitMode != want {
		t.Fatalf("init recorded mode %v, want %v (capable=%v wrap=%q link=%q)",
			sveInitMode, want, sveInitCapable, wrap, link)
	}
	switch sveInitMode {
	case sveModeWrapgoc:
		if UseSveWrapgoc {
			return
		}
		if !sveWrapgocLoadDenied || UseSveLinkname {
			t.Fatalf("wrapgoc selected but neither installed nor recorded as loader fallback: wrapgoc=%v linkname=%v denied=%v",
				UseSveWrapgoc, UseSveLinkname, sveWrapgocLoadDenied)
		}
	case sveModeLinkname:
		if !UseSveLinkname || UseSveWrapgoc {
			t.Fatalf("expected linkname, got wrapgoc=%v linkname=%v",
				UseSveWrapgoc, UseSveLinkname)
		}
	default:
		if UseSveWrapgoc || UseSveLinkname {
			t.Fatalf("expected neon, got wrapgoc=%v linkname=%v",
				UseSveWrapgoc, UseSveLinkname)
		}
	}
}

// TestSveWrapgocLoaderSuccess covers the loader-success branch in isolation:
// with wrapgoc explicitly opted in and executable mappings available, init
// must install it.
func TestSveWrapgocLoaderSuccess(t *testing.T) {
	if os.Getenv("SONIC_USE_SVE_WRAPGOC") != "1" {
		t.Skip("wrapgoc is not explicitly opted in")
	}
	if !sveInitCapable {
		t.Skip("SVE is not usable on this CPU")
	}
	if sveInitMode != sveModeWrapgoc {
		t.Fatalf("init recorded mode %v despite wrapgoc opt-in with SVE support", sveInitMode)
	}
	if sveWrapgocLoadDenied {
		t.Skip("executable mappings are denied in this environment")
	}
	if !UseSveWrapgoc || UseSveLinkname {
		t.Fatalf("expected wrapgoc after a successful loader, got wrapgoc=%v linkname=%v",
			UseSveWrapgoc, UseSveLinkname)
	}
}

// TestSveWrapgocLoaderFallback covers the loader-failure branch in isolation:
// when executable mappings are denied, init must record the failure and keep
// NEON.
func TestSveWrapgocLoaderFallback(t *testing.T) {
	if !sveWrapgocLoadDenied {
		t.Skip("executable mappings are available, nothing to check")
	}
	if UseSveWrapgoc || UseSveLinkname {
		t.Fatalf("denied executable mappings must fall back to NEON, got wrapgoc=%v linkname=%v",
			UseSveWrapgoc, UseSveLinkname)
	}
}
