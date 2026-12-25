#!/usr/bin/env bash
# The license texts of everything compiled or embedded into the binary, and a check that
# no linked Go module is under the GPL or the AGPL.
#   third-party-licenses.sh           print the list
#   third-party-licenses.sh --write   write it to THIRD_PARTY_LICENSES
#   third-party-licenses.sh --check   fail when THIRD_PARTY_LICENSES is out of date
# Every mode fails on a GPL or AGPL module and on a module without a license file.
set -euo pipefail
export LC_ALL=C
cd "$(dirname "$0")/.."

die() {
    echo "$*" >&2
    exit 1
}

case ${1:-} in
--write | --check)
    tmp=$(mktemp)
    trap 'rm -f "$tmp"' EXIT
    "./scripts/$(basename "$0")" >"$tmp"
    if [ "$1" = --write ]; then
        cat "$tmp" >THIRD_PARTY_LICENSES
    else
        cmp -s "$tmp" THIRD_PARTY_LICENSES ||
            die "THIRD_PARTY_LICENSES is out of date: run scripts/third-party-licenses.sh --write"
    fi
    exit
    ;;
"") ;;
*) die "unknown option: $1" ;;
esac

section() {
    printf '%s\n%s\n' '================================================================================' "$1"
    shift
    local f
    for f in "$@"; do
        [ -f "$f" ] || die "missing license text: $f"
        printf '\n---- %s\n\n' "$(basename "$f")"
        cat "$f"
        echo
    done
    echo
}

# What the build links, taken from the packages and not from go.mod, for both common architectures.
packages=$(
    cd core
    for arch in amd64 arm64; do
        CGO_ENABLED=0 GOOS=linux GOARCH=$arch go list -deps \
            -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}|{{.Dir}}|{{$.Dir}}{{end}}{{end}}' ./cmd/dpdf
    done | sort -u
)

# A module's notices sit at its root and sometimes next to a package: walk from each package up to the root.
declare -A files moduledirs
while IFS='|' read -r module moddir dir; do
    [ -n "$moddir" ] && [ -n "$dir" ] || die "module not downloaded: $module"
    moduledirs[${module% *}]=$moddir
    if grep -qsE 'SPDX-License-Identifier:.*\bA?GPL-' "$dir"/*.go; then
        die "GPL or AGPL source in ${module% *}"
    fi
    while :; do
        while IFS= read -r f; do
            files[$module]+="$f"$'\n'
        done < <(find "$dir" -maxdepth 1 -type f \( -iname 'copying*' -o -iname 'copyright*' -o -iname 'licen[cs]e*' \
            -o -iname 'notice*' -o -iname 'patents*' -o -iname 'unlicense*' \) ! -name '*.go')
        [ "$dir" != "$moddir" ] && [ "$dir" != / ] || break
        dir=$(dirname "$dir")
    done
done <<<"$packages"
modules=$(cut -d'|' -f1 <<<"$packages" | sort -u)

# The titles of the GPL and the AGPL are in capitals. The LGPL's title and mentions in other licenses don't match.
while IFS= read -r module; do
    [ -n "${files[$module]:-}" ] || die "no license file in $module"
    while IFS= read -r f; do
        if grep -qE 'GNU (AFFERO )?GENERAL PUBLIC LICENSE|SPDX-License-Identifier:.*\bA?GPL-' "$f"; then
            die "GPL or AGPL license in $module: $(basename "$f")"
        fi
    done < <(sort -u <<<"${files[$module]%$'\n'}")
done <<<"$modules"

moduledir() {
    [ -n "${moduledirs[$1]:-}" ] || die "$1 is no longer linked, update $0"
    printf '%s\n' "${moduledirs[$1]}"
}

cat <<'END'
Third-party software in the dpdf binary
==========================================

dpdf itself is under the MIT license, see LICENSE. This file holds the notices of
everything else that is compiled or embedded into the binary.

END

section "Go standard library and runtime" docs/licenses/go.txt

while IFS= read -r module; do
    mapfile -t found < <(sort -u <<<"${files[$module]%$'\n'}")
    section "$module" "${found[@]}"
done <<<"$modules"

# PDFium ships as a WebAssembly module inside go-pdfium, with these libraries built into it.
for f in docs/licenses/pdfium/*; do
    name=$(basename "$f")
    section "PDFium: ${name%.*}" "$f"
done
section "Emscripten runtime, in the PDFium module" docs/licenses/wasm-runtime/emscripten.txt
section "musl, in the PDFium module" docs/licenses/wasm-runtime/musl.txt
section "LLVM libc++, libc++abi and compiler-rt, in the PDFium module" docs/licenses/wasm-runtime/llvm.txt

image=$(moduledir golang.org/x/image)
section "Go font (Go Regular, embedded as the fallback for text boxes)" "$image/font/gofont/ttfs/README"

pdfcpu=$(moduledir github.com/pdfcpu/pdfcpu)
[ -f "$pdfcpu/pkg/pdfcpu/model/resources/Roboto-Regular.ttf" ] || die "pdfcpu no longer embeds Roboto, update $0"
printf '%s\n%s\n\n%s\n%s\n\n' '================================================================================' \
    "Roboto (embedded by pdfcpu)" "Copyright 2011 Google Inc. All Rights Reserved." \
    "Licensed under the Apache License, Version 2.0, printed below for dux-qml-common."

common=dux-qml-common/DCommon
[ -f dux-qml-common/LICENSE ] || die "dux-qml-common is missing: run git submodule update --init"
section "dux-qml-common (shared QML widgets, embedded)" dux-qml-common/LICENSE
section "AndroidX MaterialShapes and Material Color Utilities (in dux-qml-common)" \
    "$common/Widgets/MaterialShapes.NOTICE" "$common/Widgets/Apache-2.0.txt"
printf '%s\n\n' "Common/Hct.js is ported from Material Color Utilities, Copyright 2021 Google LLC, Apache-2.0."
printf '%s\n%s\n\n' '================================================================================' \
    "fzf-for-js (in dux-qml-common)"
sed -n '/^\/\*$/,/^\*\/$/{/^\/\*$/d;/^\*\/$/q;p}' "$common/Common/fzf.js"
echo

for font in "$common"/assets/fonts/*/; do
    mapfile -t texts < <(find "$font" -maxdepth 1 -type f ! -iname '*.ttf')
    [ ${#texts[@]} -gt 0 ] || die "no license text for the font $(basename "$font")"
    section "Font: $(basename "$font") (in dux-qml-common)" "${texts[@]}"
done

# Only QTRUNTIME=1 builds carry the runtime, the notice is listed for them.
section "dux-qt-runtime (Quickshell, LGPL-3.0-only, embedded only in QTRUNTIME=1 builds)" \
    dux-qt-runtime/LICENSE dux-qt-runtime/LICENSE-GPL

cat <<'END'
================================================================================
Code taken from other projects

The application frame and build files come from an app template by Avenge Media, parts of the theme,
settings and test harness from Dux Music, and parts of the services and widgets from
Dux Files and Dux Edit. All of them are under the MIT license:

END
cat LICENSE
