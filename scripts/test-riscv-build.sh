#!/usr/bin/env bash
# Check RISC-V 64 profile dispatch without executing RISC-V binaries.
set -euo pipefail

usage() {
    cat <<'EOF'
Usage: scripts/test-riscv-build.sh [--go GO_EXECUTABLE]

Checks public APIs, internal/riscv implementation selection, buildability, and
dependency graphs for RVA20, RVA22, RVA23, extension-option profiles,
-tags=sonic_scalar, -tags=sonic_compat, -tags=sonic_witness, and -tags=sonic_diag.
Expectations automatically adapt to the selected Go toolchain version:
  - Go < 1.21: legacy encoding/json compatibility fallback across all profiles
  - Go 1.21..1.25: refactored compat fallback by default; -tags=sonic_scalar enables pure-Go core
  - Go 1.26..1.27: RVA22 (Zbb scalar asm) and RVA23 (RVV 1.0 asm) native; RVA20 fallback;
                   -tags=sonic_scalar forces pure-Go scalar; -tags=sonic_compat forces compat
  - Go 1.28+: RVA22/RVA23 and -tags=sonic_scalar use pure-Go scalar kernels (no asm)

--go overrides SONIC_RISCV_GO (default: go on PATH).
Requires Python 3 and a Go toolchain supporting the tested profiles.
No target binaries are executed.
GOOS=linux, GOARCH=riscv64, CGO_ENABLED=0, and GOTOOLCHAIN=local are enforced.
Inherited GOFLAGS are cleared so tags cannot alter the selection matrix.
EOF
}

go_override=
while (($#)); do
    case "$1" in
        --go)
            if (($# < 2)); then usage >&2; exit 2; fi
            go_override=$2
            shift 2 ;;
        --help|-h) usage; exit 0 ;;
        *) usage >&2; exit 2 ;;
    esac
done

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
go_bin=$(command -v "${go_override:-${SONIC_RISCV_GO:-go}}")
export GOOS=linux GOARCH=riscv64 CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=
cd "$root"
python3 - "$go_bin" <<'PY'
from collections import Counter
import json
import os
from pathlib import Path
import re
import subprocess
import sys

go = sys.argv[1]
module = "github.com/bytedance/sonic"
public = [".", "./ast", "./decoder", "./encoder", "./utf8", "./unquote"]
internal = ["./internal/riscv/native/number", "./internal/riscv/decoder/optdec",
            "./internal/riscv/encoder/alg", "./internal/riscv/native", "./internal/riscv/native/kernels"]

base_operation_files = {
    "html_escape_native.go", "lex_batch_native.go",
    "nonspace_native.go", "number_scan_native.go",
    "path_masks_native.go", "quote_native.go", "scalar_ref.go",
    "skip_string_native.go", "space_native.go", "status.go", "string_decode_native.go",
    "string_scan_native.go", "structural_native.go", "traversal_masks_native.go",
    "unquote_native.go", "utf8_native.go", "min_native.go", "scanning_native.go",
}
tag_configs = [
    ("", False, False, False, False),
    ("sonic_witness", True, False, False, False),
    ("sonic_diag", True, True, False, False),
    ("sonic_witness,sonic_diag", True, True, False, False),
    ("sonic_scalar", False, False, True, False),
    ("sonic_compat", False, False, False, True),
]
assembly_entries = {
    "htmlEscape", "lexBatch", "nonSpaceMask", "numberScan", "pathMasks", "quote", "space",
    "stringDecode", "scanStringRelaxed", "scanStringStrict", "scanStringRelaxedBlock",
    "scanStringStrictBlock", "skipContainer", "traversalMasks", "utf8Scan",
}

pairs = [
    ("", "sonic_riscv64.go", "compat_riscv64.go"),
    ("/ast", "api_riscv64.go", "api_compat_riscv64.go"),
    ("/decoder", "decoder_native_riscv64.go", "decoder_compat_riscv64.go"),
    ("/encoder", "encoder_native_riscv64.go", "encoder_compat_riscv64.go"),
    ("/utf8", "utf8_riscv64.go", "utf8_fallback_riscv64.go"),
    ("/unquote", "unquote_riscv64.go", "unquote_fallback_riscv64.go"),
    ("/internal/riscv/native/number", "scan_go.go", "scan_generic.go"),
    ("/internal/riscv/encoder/alg", "spec.go", "spec_compat.go"),
]
legacy_fallback_pairs = [
    ("", "compat.go", "sonic_riscv64.go"),
    ("/ast", "api_compat.go", "api_riscv64.go"),
    ("/decoder", "decoder_compat.go", "decoder_native_riscv64.go"),
    ("/encoder", "encoder_compat.go", "encoder_native_riscv64.go"),
    ("/utf8", "utf8_fallback.go", "utf8_riscv64.go"),
    ("/unquote", "unquote_fallback.go", "unquote_riscv64.go"),
]
forbidden_public_deps = [
    module + "/internal/rt",
    module + "/internal/native/avx2",
    module + "/internal/native/neon",
    module + "/internal/native/sse",
    module + "/internal/decoder/optdec",
    module + "/internal/decoder/jitdec",
    module + "/internal/encoder",
    module + "/internal/jit",
    module + "/loader",
    "github.com/bytedance/sonic/loader",
    "github.com/bytedance/gopkg",
    "github.com/cloudwego/base64x",
    "github.com/klauspost/cpuid/v2",
    "github.com/twitchyliquid64/golang-asm",
    "golang.org/x/arch",
]
forbidden_exact_deps = {
    module + "/internal/native",
    module + "/internal/cpu",
    module + "/internal/caching",
    module + "/internal/optcaching",
    module + "/internal/resolver",
    module + "/internal/compat",
    module + "/internal/envs",
    module + "/internal/utils",
}
cases = [
    ("rva20u64", False, False),
    ("rva22u64", True, False),
    ("rva22u64,zicond,zfa,zawrs,zcb", True, False),
    ("rva23u64", True, True),
    ("rva23u64,zacas,zabha", True, True),
]


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def parse_go_version(version_str):
    m = re.search(r"go(\d+)\.(\d+)", version_str)
    require(m is not None, f"unable to parse Go version from {version_str!r}")
    return int(m.group(1)), int(m.group(2))


def packages(env, targets, deps=False, tags=""):
    args = [go, "list", "-json"]
    if tags:
        args.append(f"-tags={tags}")
    if deps:
        args.append("-deps")
    else:
        args.append("-e")
    raw = subprocess.check_output(args + targets, env=env, text=True)
    decoder = json.JSONDecoder()
    result = {}
    while raw.strip():
        value, end = decoder.raw_decode(raw.lstrip())
        result[value["ImportPath"]] = value
        raw = raw.lstrip()[end:]
    return result


version_line = subprocess.check_output([go, "version"], text=True).strip()
print(version_line)
go_major, go_minor = parse_go_version(version_line)
has_riscv_core = (go_major, go_minor) >= (1, 21)
has_riscv_native_go = (go_major, go_minor) >= (1, 26)
has_riscv_native_asm = (1, 26) <= (go_major, go_minor) < (1, 28)

checked = 0

if not has_riscv_core:
    # Go < 1.21 intentionally falls back to origin/main compat files (go.mod is go 1.18).
    for tags in ("", "sonic_scalar", "sonic_compat"):
        env = dict(os.environ)
        label = f"go{go_major}.{go_minor} (tags={tags or 'default'})"
        selected = packages(env, public, tags=tags)
        for suffix, wanted, absent in legacy_fallback_pairs:
            pkg = selected[module + suffix]
            require(not pkg.get("Error"), f"{label}: {pkg.get('Error')}")
            files = pkg.get("GoFiles", [])
            require(wanted in files and absent not in files,
                    f"{label}: {module + suffix} selected {files}; expected {wanted}")
        args = [go, "build"] + ([f"-tags={tags}"] if tags else []) + public
        subprocess.check_call(args, env=env)
        checked += 1
        print(f"PASS {label}: legacy compat fallback (Go < 1.21)")
    print(f"PASS {checked} build-selection configurations")
    sys.exit(0)

def probe_goriscv64(profile):
    env = dict(os.environ, GORISCV64=profile)
    probe = subprocess.run([go, "env", "GORISCV64"], env=env,
                           stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    if probe.returncode == 0 and probe.stdout.strip() == profile:
        return True, ""
    if probe.returncode == 0 and probe.stdout.strip() == "":
        return False, "toolchain ignores GORISCV64"
    if probe.returncode and "invalid GORISCV64" in probe.stderr:
        return False, f"toolchain does not support GORISCV64={profile}"
    raise RuntimeError(f"GORISCV64={profile}: unexpected go env result rc={probe.returncode} out={probe.stdout!r} err={probe.stderr!r}")


supports_goriscv64, goriscv_reason = probe_goriscv64("rva20u64")
if supports_goriscv64:
    active_cases = cases
    active_build_checks = [
        ("rva20u64", ""),
        ("rva22u64", ""),
        ("rva23u64", ""),
        ("rva20u64", "sonic_scalar"),
        ("rva22u64", "sonic_compat"),
    ]
else:
    print(f"NOTE: {goriscv_reason}; verifying default riscv64 baseline backends only (compat, sonic_scalar, sonic_compat)")
    active_cases = [("", False, False)]
    active_build_checks = [
        ("", ""),
        ("", "sonic_scalar"),
        ("", "sonic_compat"),
    ]

for tags, expect_witness, expect_diag, is_scalar_tag, is_compat_tag in tag_configs:
    tag_label = f"tags={tags or 'default'}"
    native_sources = None
    native_source_profile = None
    native_tests = None
    for profile, profile_rva22_plus, profile_rva23 in active_cases:
        if profile:
            env = dict(os.environ, GORISCV64=profile)
            label = f"GORISCV64={profile} ({tag_label})"
            ok, reason = probe_goriscv64(profile)
            if not ok:
                print(f"SKIP {label}: {reason}")
                continue
        else:
            env = dict(os.environ)
            env.pop("GORISCV64", None)
            label = f"default-riscv64 ({tag_label})"

        checked += 1
        native = (not is_compat_tag) and ((profile_rva22_plus and has_riscv_native_go) or is_scalar_tag)
        uses_asm = native and (not is_scalar_tag) and has_riscv_native_asm
        vector = uses_asm and profile_rva23

        selected = packages(env, public + internal + ["./internal/riscv/jsonscan"], tags=tags)
        for suffix, native_file, fallback_file in pairs:
            pkg = selected[module + suffix]
            require(not pkg.get("Error"), f"{label}: {pkg.get('Error')}")
            files = pkg.get("GoFiles", [])
            wanted, absent = ((native_file, fallback_file) if native
                              else (fallback_file, native_file))
            require(wanted in files and absent not in files,
                    f"{label}: {module + suffix} selected {files}; expected {wanted}")

        # Verify jsonscan witness/diag file selection matches the build-tag matrix.
        js_files = set(selected[module + "/internal/riscv/jsonscan"].get("GoFiles", []))
        if expect_witness:
            require("witness_on.go" in js_files and "witness_off.go" not in js_files,
                    f"{label}: expected witness_on.go in jsonscan, got {sorted(js_files)}")
            want_kw = "kernels_native_witness.go" if native else "kernels_compat_witness.go"
            require(want_kw in js_files,
                    f"{label}: expected {want_kw} in jsonscan, got {sorted(js_files)}")
        else:
            require("witness_off.go" in js_files and "witness_on.go" not in js_files
                    and "kernels_native_witness.go" not in js_files
                    and "kernels_compat_witness.go" not in js_files,
                    f"{label}: default build selected witness files in jsonscan: {sorted(js_files)}")
        if expect_diag:
            require("diag_on.go" in js_files and "diag_off.go" not in js_files,
                    f"{label}: expected diag_on.go in jsonscan, got {sorted(js_files)}")
        else:
            require("diag_off.go" in js_files and "diag_on.go" not in js_files,
                    f"{label}: expected diag_off.go in jsonscan, got {sorted(js_files)}")

        if native:
            pkg = selected[module + "/internal/riscv/native"]
            files = pkg.get("GoFiles", [])
            require("skip_go.go" in files and
                    not {"skip_token_go.go", "skip_scalar_riscv64.go", "skip_rvv_riscv64.go"}.intersection(files),
                    f"{label}: expected shared traversal implementation: {files}")
            require("path_string_go.go" in files and
                    not {"path_string_scalar_riscv64.go", "path_string_rvv_riscv64.go"}.intersection(files),
                    f"{label}: expected shared path string implementation: {files}")
            tests = {kind: sorted(pkg.get(kind, []))
                     for kind in ("TestGoFiles", "XTestGoFiles")}
            require("skip_token_native_test.go" in tests["TestGoFiles"],
                    f"{label}: shared traversal parity tests are excluded")
            if native_tests is None:
                native_tests = tests
            else:
                require(tests == native_tests,
                        f"{label}: native traversal test coverage differs across profiles: {tests}")

        for suffix, available in [("/internal/riscv/native", native),
                                  ("/internal/riscv/native/kernels", native)]:
            pkg = selected[module + suffix]
            if available:
                require(not pkg.get("Error") and pkg.get("GoFiles"),
                        f"{label}: expected usable {module + suffix}: {pkg.get('Error')}")
            else:
                error = pkg.get("Error", {}).get("Err", "")
                require(not pkg.get("GoFiles") and "build constraints exclude all Go files" in error,
                        f"{label}: expected excluded {module + suffix}: {error}")
                require(not pkg.get("SFiles"),
                        f"{label}: excluded {module + suffix} selected assembly")

        dependencies = packages(env, public, deps=True, tags=tags)
        for forbidden in forbidden_public_deps:
            require(not any(d == forbidden or d.startswith(forbidden + "/") for d in dependencies),
                    f"{label}: forbidden legacy dependency {forbidden} leaked into RISC-V public graph")
        for forbidden in forbidden_exact_deps:
            require(forbidden not in dependencies,
                    f"{label}: forbidden legacy dependency {forbidden} leaked into RISC-V public graph")
        for suffix in ["/internal/riscv/native", "/internal/riscv/native/kernels", "/internal/riscv/decoder/optdec"]:
            require((module + suffix in dependencies) == native,
                    f"{label}: unexpected public dependency on {module + suffix}")
        for suffix in ["/internal/riscv/native/rvv", "/internal/riscv/native/scalar"]:
            require(module + suffix not in dependencies,
                    f"{label}: unexpected public dependency on {module + suffix}")

        if native:
            sources = {}
            for name, dependency in dependencies.items():
                if name != module and not name.startswith(module + "/"):
                    continue
                files = set(dependency.get("GoFiles", [])) | set(dependency.get("CgoFiles", []))
                sources[name] = sorted(files)
            if native_sources is None:
                native_sources, native_source_profile = sources, profile
            else:
                differences = {
                    name: {native_source_profile: native_sources.get(name),
                           profile: sources.get(name)}
                    for name in sorted(native_sources.keys() | sources.keys())
                    if native_sources.get(name) != sources.get(name)
                }
                require(not differences,
                        f"{label}: production Go implementations differ from "
                        f"{native_source_profile}: {differences}")

            pkg = selected[module + "/internal/riscv/native/kernels"]
            files = set(pkg["GoFiles"])
            entry_file = "asm_entries.go" if uses_asm else "asm_scalar.go"
            witness_file = "lex_witness_on.go" if expect_witness else "lex_witness_off.go"
            expected_files = base_operation_files | {entry_file, witness_file}
            require(files == expected_files,
                    f"{label}: shared operation wrappers differ: "
                    f"missing={sorted(expected_files - files)}, extra={sorted(files - expected_files)}")
            assembly = pkg.get("SFiles", [])
            if uses_asm:
                suffix = "_rvv_riscv64.s" if vector else "_scalar_riscv64.s"
                require(assembly and all(name.endswith(suffix) for name in assembly),
                        f"{label}: unexpected assembly implementation files {assembly}")
                entries = Counter()
                for name in assembly:
                    source = (Path(pkg["Dir"]) / name).read_text()
                    entries.update(re.findall(r"^TEXT\s+·(\w+)\(SB\)", source, re.MULTILINE))
                require(all(entries[name] == 1 for name in assembly_entries),
                        f"{label}: expected exactly one implementation of each shared "
                        f"assembly entry, found {dict(entries)}")
            else:
                require(not assembly,
                        f"{label}: pure-Go scalar mode must not select assembly files: {assembly}")

            optdec_pkg = selected[module + "/internal/riscv/decoder/optdec"]
            optdec_assembly = optdec_pkg.get("SFiles", [])
            require(not optdec_assembly,
                    f"{label}: expected zero optdec assembly files after LexBatch convergence, got {optdec_assembly}")

        mode_label = (
            "RVV" if vector
            else "scalar-asm" if uses_asm
            else "pure-go-scalar" if native
            else "fallback"
        )
        print(f"PASS {label}: {mode_label}")

# Verify repo-wide `go build ./...` and `./fuzz` compilation across native, scalar, and fallback profiles.
for profile, tags in active_build_checks:
    if profile:
        env = dict(os.environ, GORISCV64=profile)
        ok, _ = probe_goriscv64(profile)
        if not ok:
            continue
        prof_label = f"GORISCV64={profile}"
    else:
        env = dict(os.environ)
        env.pop("GORISCV64", None)
        prof_label = "default-riscv64"
    tag_args = [f"-tags={tags}"] if tags else []
    subprocess.check_call([go, "build"] + tag_args + ["./..."], env=env)
    subprocess.check_call([go, "test", "-c", "-o", os.devnull] + tag_args + ["./fuzz"], env=env)
    print(f"PASS repo build + fuzz compile: {prof_label} (tags={tags or 'default'})")

print(f"PASS {checked} build-selection configurations + repo/fuzz build checks")
PY
