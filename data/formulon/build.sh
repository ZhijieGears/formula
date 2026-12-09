#!/usr/bin/env bash
# build.sh OUT WASI_SDK_TAR FORMULON_TAR DOUBLE_CONVERSION_TAR MINIZ_ZIP PUGIXML_TAR PCRE2_TAR builds formulon.wasm, the
# engine of calculate, to OUT: Formulon v0.19.0 (the C ABI of src/c_api) with data/formulon/glue.cpp, compiled by
# wasi-sdk 34 for wasm32-wasip1 as a reactor. data/build runs it with the archives its recipe pins by sha256 and checks
# the result. Formulon builds with CMake and FetchContent; this script compiles the same sources with the same
# definitions directly, so the build needs neither CMake nor a network:
#
#   - Formulon's engine: the FORMULON_CORE_SOURCES of its CMakeLists.txt, with the codegen flags of
#     cmake/FormulonWarnings.cmake (-fno-exceptions -fno-rtti -ffp-contract=off) and -O3 as its release WASM builds
#     (cmake/FormulonWasm.cmake), with data/formulon/fixes.patch (where Formulon departs from Microsoft's documentation
#     of Excel: DATE's day count in the 1900 date system, the case of a lower-case am/pm or a/p in a number format).
#     Nothing else changes: wasi-sdk's libc++ for wasm32-wasip1 has the pthread API (wasi-libc's
#     single-threaded stubs), so the threading code compiles, and only fm_workbook_recalc_parallel and
#     fm_workbook_recalc_full_parallel start threads, which glue.cpp never calls;
#   - its dependencies at the versions its cmake/Fetch*.cmake pin: miniz 3.1.2 (MINIZ_NO_STDIO), pugixml 1.16
#     (PUGIXML_COMPACT, PUGIXML_NO_EXCEPTIONS), PCRE2 10.49 (8-bit, Unicode, no JIT, the heap and match limits of
#     cmake/FetchPcre2.cmake), double-conversion 3.4.0.
#
# WASI has no time zone, so NOW and TODAY ask the host for the local UTC offset (FORMULON_WASM_HOST_UTC_OFFSET, an
# env.formulon_host_utc_offset import, as Formulon's own standalone WASM builds; src/utils/date_time.cpp).
# The stack is the 1572864 bytes Formulon's WASM builds reserve (cmake/FormulonWasm.cmake: about 2.4 times the
# deepest stack its tests/wasm/stack_probe.cpp measures). JOBS (default 4) compilers run at once.
set -euo pipefail
[[ $# -eq 7 ]] || { echo "usage: build.sh OUT WASI_SDK_TAR FORMULON_TAR DOUBLE_CONVERSION_TAR MINIZ_ZIP PUGIXML_TAR PCRE2_TAR" >&2; exit 2; }
here="$(cd "$(dirname "$0")" && pwd)"
out="$1"
work="$(mktemp -d "${TMPDIR:-/tmp}/formulonwasm.XXXXXX")"
trap 'rm -rf "$work"' EXIT

mkdir "$work/sdk" "$work/formulon" "$work/dc" "$work/miniz" "$work/pugixml" "$work/pcre2" "$work/obj"
tar -xzf "$2" -C "$work/sdk" --strip-components=1
tar -xzf "$3" -C "$work/formulon" --strip-components=1
tar -xzf "$4" -C "$work/dc" --strip-components=1
unzip -q "$5" -d "$work/miniz"
tar -xzf "$6" -C "$work/pugixml" --strip-components=1
tar -xjf "$7" -C "$work/pcre2" --strip-components=1
patch -s -p1 -d "$work/formulon" <"$here/fixes.patch"
cp "$here/glue.cpp" "$work/formulon/glue.cpp"

# PCRE2's generic configuration (src/config.h.generic, whose limits are those of cmake/FetchPcre2.cmake), header and
# character tables, as its NON-AUTOTOOLS-BUILD says for builds without its build systems.
cp "$work/pcre2/src/config.h.generic" "$work/pcre2/src/config.h"
cp "$work/pcre2/src/pcre2.h.generic" "$work/pcre2/src/pcre2.h"
cp "$work/pcre2/src/pcre2_chartables.c.dist" "$work/pcre2/src/pcre2_chartables.c"

sdk="$work/sdk"
target=(--target=wasm32-wasip1 "--sysroot=$sdk/share/wasi-sysroot" "-ffile-prefix-map=$work=/formulon")
common=(-O3 -DNDEBUG -fno-exceptions -ffp-contract=off -fvisibility=hidden)
cxx=("$sdk/bin/clang++" "${target[@]}" "${common[@]}" -std=c++17 -fno-rtti -fvisibility-inlines-hidden
	-DFORMULON_WASM_HOST_UTC_OFFSET -DPUGIXML_COMPACT -DPUGIXML_NO_EXCEPTIONS -DPCRE2_STATIC
	"-I$work/formulon/src" "-I$work/miniz" "-I$work/pugixml/src" "-I$work/pcre2/src" "-I$work/dc")
cc=("$sdk/bin/clang" "${target[@]}" "${common[@]}" -std=c11)

{
	awk '/^set\(FORMULON_CORE_SOURCES/{f=1;next} f&&/^\)/{exit} f{print "cxx formulon/" $1}' "$work/formulon/CMakeLists.txt"
	echo "cxx formulon/glue.cpp"
	for f in "$work"/dc/double-conversion/*.cc; do echo "cxx dc/double-conversion/${f##*/}"; done
	echo "pugi pugixml/src/pugixml.cpp"
	echo "miniz miniz/miniz.c"
	for f in auto_possess chartables chkdint compile compile_cgroup compile_class config context convert dfa_match error \
		extuni find_bracket jit_compile maketables match match_data match_next newline ord2utf pattern_info script_run \
		serialize string_utils study substitute substring tables ucd valid_utf xclass; do
		echo "pcre2 pcre2/src/pcre2_$f.c"
	done
} >"$work/sources"

compile() {
	local kind="$1" src="$2" obj
	obj="$work/obj/$(tr '/' '_' <<<"$src").o"
	case "$kind" in
	cxx) "${cxx[@]}" -c "$work/$src" -o "$obj" ;;
	pugi) "${cxx[@]}" -c "$work/$src" -o "$obj" ;;
	miniz) "${cc[@]}" -DMINIZ_NO_STDIO -c "$work/$src" -o "$obj" ;;
	pcre2) "${cc[@]}" -DHAVE_CONFIG_H -DPCRE2_STATIC -DPCRE2_CODE_UNIT_WIDTH=8 -DSUPPORT_UNICODE "-I$work/pcre2/src" \
		-c "$work/$src" -o "$obj" ;;
	esac
}
export -f compile
export work
export cxx_s="${cxx[*]}" cc_s="${cc[*]}"
# xargs runs each compile in a fresh bash, which does not inherit arrays: rebuild them from the exported strings
# (no path here contains a space: mktemp's and the archives' names).
xargs -P "${JOBS:-4}" -L 1 bash -c 'read -ra cxx <<<"$cxx_s"; read -ra cc <<<"$cc_s"; compile "$@"' _ <"$work/sources"

mapfile -t objs < <(find "$work/obj" -name '*.o' | LC_ALL=C sort)
"$sdk/bin/clang++" "${target[@]}" -O3 -mexec-model=reactor -Wl,-z,stack-size=1572864 -Wl,--strip-all \
	-Wl,--max-memory=4294967296 -o "$work/formulon.wasm" "${objs[@]}"
cp "$work/formulon.wasm" "$out"
