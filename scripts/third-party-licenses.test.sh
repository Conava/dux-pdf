#!/usr/bin/env bash
# Tests third-party-licenses.sh on a made-up source tree, and that nothing of the real license files is lost.
set -euo pipefail
export LC_ALL=C
repo=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

failed=0
ok() { echo "ok - $1"; }
not_ok() {
    echo "not ok - $1"
    failed=1
}
check() { # name, command...
    local name=$1
    shift
    if "$@"; then ok "$name"; else not_ok "$name"; fi
}
lines_with() { grep -acF -- "$1" "$2" || true; }

# Every line of the given files is in the list, however the list wraps it. Lines of only punctuation may be missing.
holds_all() { # list, files...
    awk '
        { gsub(/[ \t\r\f]+/, " "); sub(/^ /, ""); sub(/ $/, "") }
        FNR == 1 { file++ }
        file == 1 { if ($0 != "") list = list " " $0; next }
        /[^ -\/:-@[-`{-~]/ && !index(list, $0) { print "missing from " FILENAME ": " $0; lost = 1 }
        END { exit lost || file < 2 }' "$@"
}

tree=$tmp/tree
mods=$tmp/mods
common=$tree/dux-qml-common/DCommon
mkdir -p "$tmp/bin" "$tree"/{scripts,core,docs/licenses/{pdfium,wasm-runtime},dux-qt-runtime} \
    "$common"/{Widgets,Common,assets/fonts/plain} "$mods"/{a,b/sub,c,mixed,image,gpl,bare} \
    "$mods/pdfcpu/pkg/pdfcpu/model/resources"
cp "$repo/scripts/third-party-licenses.sh" "$tree/scripts/"

mit='Permission is hereby granted, free of charge, to any person obtaining a copy
of this software, subject to the following conditions:

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT THE USE OR OTHER DEALINGS IN THE
SOFTWARE.'
bsd='Redistribution and use in source and binary forms are permitted, EVEN IF
ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.'
apache='    Apache License
    Version 2.0, January 2004

  1. Definitions of any such warranty or additional liability.'
ofl='SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007
OTHER DEALINGS IN THE FONT SOFTWARE.'

printf 'MIT License\n\nCopyright (c) 2020 A\n© 李四\n*****\n\n%s\n' "$mit" >"$mods/a/LICENSE"
# The same words on one line, below a name in Latin-1.
printf 'Copyright \251 2021 B\374ro\n\n%s\n' "$(tr '\n' ' ' <<<"$mit" | tr -s ' ')" >"$mods/b/LICENSE"
printf 'B has a notice of its own.\n' >"$mods/b/NOTICE"
printf 'Copyright 2022 Subpackage\n\n%s\n' "$bsd" >"$mods/b/sub/LICENSE"
printf 'The folder has a notice too.\n' >"$mods/b/sub/NOTICE"
printf 'Copyright (c) 2022 C\n\n%s\n' "${mit/IS PROVIDED/COMES}" >"$mods/c/LICENSE"
{
    printf 'Part %s of the mixed license.\n' 1 2 3 4 5 6 7 8 9 10 11 12
    printf 'Copyright 2023 Mixed\n\n%s\n\nWhat follows the terms.\n' "$mit"
} >"$mods/mixed/LICENSE"
printf 'Copyright 2009 Image\n\n%s\n' "$bsd" >"$mods/image/LICENSE"
printf 'Copyright 2019 Pdfcpu\n\n%s\n' "$apache" >"$mods/pdfcpu/LICENSE.txt"
touch "$mods/pdfcpu/pkg/pdfcpu/model/resources/Roboto-Regular.ttf"
printf 'GNU GENERAL PUBLIC LICENSE\n' >"$mods/gpl/COPYING"
printf 'Copyright 2009 Go\n\n%s\n' "$bsd" >"$tree/docs/licenses/go.txt"
printf 'Font terms.\n' >"$tree/docs/licenses/go-font.txt"
printf 'Copyright 2024 One\n\n%s\n' "${mit/IS PROVIDED/COMES}" >"$tree/docs/licenses/pdfium/one.txt"
for f in emscripten musl llvm; do printf 'Terms of %s.\n' $f >"$tree/docs/licenses/wasm-runtime/$f.txt"; done
printf 'MIT License\n\nCopyright (c) 2025 Common\n\n%s\n' "$mit" >"$tree/dux-qml-common/LICENSE"
printf 'Shapes notice.\n' >"$common/Widgets/MaterialShapes.NOTICE"
printf '%s\n' "$apache" >"$common/Widgets/Apache-2.0.txt"
printf '/*\nfzf terms.\n*/\ncode\n' >"$common/Common/fzf.js"
printf 'Copyright 2014 Plain\n\n---------\n%s\n' "$ofl" >"$common/assets/fonts/plain/OFL.txt"
touch "$common/assets/fonts/plain/Plain.ttf"
printf 'The LGPL.\n' >"$tree/dux-qt-runtime/LICENSE"
printf 'The GPL it adds to.\n' >"$tree/dux-qt-runtime/LICENSE-GPL"

# Stands in for go list, which prints: module version|module directory|package directory
cat >"$tmp/bin/go" <<'END'
#!/bin/sh
cat "$PACKAGES"
[ ! -f "$PACKAGES.$GOARCH" ] || cat "$PACKAGES.$GOARCH"
END
chmod +x "$tmp/bin/go"
export PACKAGES=$tmp/packages
{
    printf 'example.org/a v1.0.0|%s|%s\n' "$mods/a" "$mods/a"
    printf 'example.org/b v1.0.0|%s|%s\n' "$mods/b" "$mods/b/sub"
    printf 'example.org/c v1.0.0|%s|%s\n' "$mods/c" "$mods/c"
    printf 'example.org/mixed v1.0.0|%s|%s\n' "$mods/mixed" "$mods/mixed"
    printf 'github.com/pdfcpu/pdfcpu v1.0.0|%s|%s\n' "$mods/pdfcpu" "$mods/pdfcpu"
    printf 'golang.org/x/image v1.0.0|%s|%s\n' "$mods/image" "$mods/image"
} >"$PACKAGES"
run() { PATH=$tmp/bin:$PATH GO=go "$tree/scripts/third-party-licenses.sh" "$@"; }

run >"$tmp/list"
cat >"$tmp/want" <<END
================================================================================
MIT License, wording 1 of 2

example.org/a v1.0.0
    MIT License
    Copyright (c) 2020 A
    © 李四

example.org/b v1.0.0
    Copyright $(printf '\251') 2021 B$(printf '\374')ro

example.org/mixed v1.0.0
    (in its own section above)

dux-qml-common (shared QML widgets, embedded)
    MIT License
    Copyright (c) 2025 Common

----

$mit

END
awk '/^=+$/ { held = $0; next } held { on = $0 == "MIT License, wording 1 of 2"; if (on) print held; held = "" } on' \
    "$tmp/list" >"$tmp/got"
check "the names and copyright lines of a shared text are above it" diff -a "$tmp/want" "$tmp/got"
check "a license of one folder names the folder, among the shared terms and in a section" \
    [ "$(grep -A2 '^example.org/b v1.0.0 (sub)$' "$tmp/list")" = "example.org/b v1.0.0 (sub)

---- NOTICE
--
example.org/b v1.0.0 (sub)
    Copyright 2022 Subpackage" ]
check "a text with other words is printed as well" \
    [ "$(lines_with 'THE SOFTWARE COMES "AS IS"' "$tmp/list")" = 1 ]
check "the Apache license is printed once" [ "$(lines_with '1. Definitions of' "$tmp/list")" = 1 ]
check "a text inside a larger one points to the shared copy" \
    [ "$(grep -A1 -B2 '^\[MIT License, wording 1 of 2, printed at the end\]$' "$tmp/list" | head -1)" = "Copyright 2023 Mixed" ]

mapfile -t sources < <(find "$mods"/{a,b,c,mixed,image,pdfcpu} "$tree/docs" "$tree/dux-qml-common" -type f \
    ! -name '*.ttf' ! -name '*.js')
check "every line of every license is in the list" holds_all "$tmp/list" "${sources[@]}"

check "the Qt runtime is left out when it isn't built in" [ "$(lines_with 'LGPL' "$tmp/list")" = 0 ]
run --qtruntime >"$tmp/withruntime" || true
check "the Qt runtime is listed when it is built in" \
    holds_all "$tmp/withruntime" "$tree/dux-qt-runtime/LICENSE" "$tree/dux-qt-runtime/LICENSE-GPL" "${sources[@]}"

# A source archive has its modules in core/vendor, and go list gives them no directory.
mkdir -p "$tree/core/vendor/example.org" "$tree/core/vendor/github.com/pdfcpu" "$tree/core/vendor/golang.org/x"
cp -R "$mods"/{a,b,c,mixed} "$tree/core/vendor/example.org/"
cp -R "$mods/pdfcpu" "$tree/core/vendor/github.com/pdfcpu/"
cp -R "$mods/image" "$tree/core/vendor/golang.org/x/"
cp "$PACKAGES" "$tmp/cached"
sed -E "s,^([^ ]+) ([^|]+)\|$mods/[a-z]+\|$mods/[a-z]+,\1 \2||$tree/core/vendor/\1," "$tmp/cached" >"$PACKAGES"
run >"$tmp/vendored" || true
check "vendored modules give the same list" cmp "$tmp/list" "$tmp/vendored"

refuses() { # message, line for go list
    cp "$tmp/cached" "$PACKAGES"
    echo "$2" >>"$PACKAGES"
    ! run >/dev/null 2>"$tmp/err" && grep -qF "$1" "$tmp/err"
}
check "a GPL module is refused" refuses "GPL or AGPL license in example.org/gpl v1" \
    "example.org/gpl v1|$mods/gpl|$mods/gpl"
echo "example.org/gpl v1|$mods/gpl|$mods/gpl" >"$PACKAGES.arm64"
check "a GPL module that only arm64 links is refused" refuses "GPL or AGPL license in example.org/gpl v1" \
    "$(head -1 "$tmp/cached")"
rm "$PACKAGES.arm64"
printf '// SPDX-License-Identifier: AGPL-3.0-only\n' >"$mods/bare/x.go"
check "AGPL source is refused" refuses "GPL or AGPL source in example.org/bare" \
    "example.org/bare v1|$mods/bare|$mods/bare"
rm "$mods/bare/x.go"
check "a module without a license is refused" refuses "no license file in example.org/bare v1" \
    "example.org/bare v1|$mods/bare|$mods/bare"

cat >"$tmp/bin/go" <<'END'
#!/bin/sh
cat "$PACKAGES"
[ "$GOARCH" != amd64 ]
END
cp "$tmp/cached" "$PACKAGES"
fails() { ! "$@" >/dev/null 2>&1; }
check "a failed go list for one architecture fails the list" fails run

cd "$repo/core"
CGO_ENABLED=0 go list -deps -f '{{with .Module}}{{if not .Main}}{{or .Dir (print "vendor/" .Path)}}{{end}}{{end}}' \
    ./cmd/dpdf | sort -u >"$tmp/dirs"
mapfile -t sources < <(
    while IFS= read -r dir; do
        find "$dir" -maxdepth 1 -type f \( -name 'LICENSE*' -o -name 'NOTICE*' -o -name 'PATENTS*' -o -name 'COPYING*' \)
    done <"$tmp/dirs"
    find ../docs/licenses -type f ! -name README.md
    find ../dux-qml-common/DCommon/assets/fonts -type f ! -iname '*.ttf'
    echo ../dux-qml-common/LICENSE
)
../scripts/third-party-licenses.sh >"$tmp/real"
check "nothing of the real licenses is lost" holds_all "$tmp/real" "${sources[@]}"

exit $failed
