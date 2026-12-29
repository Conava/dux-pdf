#!/usr/bin/env bash
# Prints the license texts of everything compiled or embedded into the binary. Terms that several of them
# share word for word are printed once. It fails on a Go module that is under the GPL or the AGPL or has no
# license file.
#   third-party-licenses.sh [--qtruntime]
# --qtruntime is for a build with QTRUNTIME=1, which has dux-qt-runtime in it.
set -euo pipefail
shopt -s inherit_errexit
export LC_ALL=C
cd "$(dirname "$0")/.."

die() {
    echo "$*" >&2
    exit 1
}

qtruntime=false
case ${1:-} in
--qtruntime) qtruntime=true ;;
"") ;;
*) die "unknown option: $1" ;;
esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

add() { # name, license files...
    local name=$1 f
    shift
    for f in "$@"; do
        [ -f "$f" ] || die "missing license text: $f"
        printf '%s\t%s\n' "$name" "$f" >>"$tmp/texts"
    done
}

# What the build links, taken from the packages and not from go.mod, for both common architectures.
packages=$(
    cd core
    for arch in amd64 arm64; do
        CGO_ENABLED=0 GOOS=linux GOARCH=$arch "${GO:-go}" list -deps \
            -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}|{{.Dir}}|{{$.Dir}}{{end}}{{end}}' ./cmd/dpdf
    done | sort -u
)

# A module's notices sit at its root and sometimes next to a package: walk from each package up to the root.
declare -A files moduledirs
while IFS='|' read -r module moddir dir; do
    # In a source archive the modules are vendored, and go list names no directory for them.
    [ -n "$moddir" ] || moddir=$PWD/core/vendor/${module% *}
    [ -d "$moddir" ] && [ -n "$dir" ] || die "module not downloaded: $module"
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

add "Go standard library and runtime" docs/licenses/go.txt

while IFS= read -r module; do
    mapfile -t found < <(sort -u <<<"${files[$module]%$'\n'}")
    for f in "${found[@]}"; do
        folder=$(dirname "${f#"${moduledirs[${module% *}]}/"}")
        if [ "$folder" = . ]; then add "$module" "$f"; else add "$module ($folder)" "$f"; fi
    done
done <<<"$modules"

# PDFium ships as a WebAssembly module inside go-pdfium, with these libraries built into it.
for f in docs/licenses/pdfium/*; do
    name=$(basename "$f")
    add "PDFium: ${name%.*}" "$f"
done
add "Emscripten runtime, in the PDFium module" docs/licenses/wasm-runtime/emscripten.txt
add "musl, in the PDFium module" docs/licenses/wasm-runtime/musl.txt
add "LLVM libc++, libc++abi and compiler-rt, in the PDFium module" docs/licenses/wasm-runtime/llvm.txt

moduledir golang.org/x/image >/dev/null
add "Go font (Go Regular, embedded as the fallback for text boxes)" docs/licenses/go-font.txt

common=dux-qml-common/DCommon
[ -f dux-qml-common/LICENSE ] || die "dux-qml-common is missing: run git submodule update --init"
add "dux-qml-common (shared QML widgets, embedded)" dux-qml-common/LICENSE

apache=$common/Widgets/Apache-2.0.txt
pdfcpu=$(moduledir github.com/pdfcpu/pdfcpu)
[ -f "$pdfcpu/pkg/pdfcpu/model/resources/Roboto-Regular.ttf" ] || die "pdfcpu no longer embeds Roboto, update $0"
{ printf 'Copyright 2011 Google Inc. All Rights Reserved.\n\n' && cat "$apache"; } >"$tmp/roboto"
add "Roboto (embedded by pdfcpu)" "$tmp/roboto"
add "AndroidX MaterialShapes (in dux-qml-common)" "$common/Widgets/MaterialShapes.NOTICE" "$apache"
{ printf 'Common/Hct.js is ported from it.\nCopyright 2021 Google LLC\n\n' && cat "$apache"; } >"$tmp/hct"
add "Material Color Utilities (in dux-qml-common)" "$tmp/hct"

sed -n '/^\/\*$/,/^\*\/$/{/^\/\*$/d;/^\*\/$/q;p}' "$common/Common/fzf.js" >"$tmp/fzf"
[ -s "$tmp/fzf" ] || die "no license text in fzf.js"
add "fzf-for-js (in dux-qml-common)" "$tmp/fzf"

for font in "$common"/assets/fonts/*/; do
    mapfile -t texts < <(find "$font" -maxdepth 1 -type f ! -iname '*.ttf')
    [ ${#texts[@]} -gt 0 ] || die "no license text for the font $(basename "$font")"
    add "Font: $(basename "$font") (in dux-qml-common)" "${texts[@]}"
done

if $qtruntime; then
    add "dux-qt-runtime (Quickshell, LGPL-3.0-only)" dux-qt-runtime/LICENSE dux-qt-runtime/LICENSE-GPL
fi

cat <<'END'
Third-party software in the dpdf binary
=======================================

dpdf itself is under the MIT license, see LICENSE. This file holds the notices of
everything else that is compiled or embedded into the binary. License terms that
several of them share are printed once, at the end, below the names and copyright
lines of what they apply to.

END

# Terms are cut out of a text from the line that begins with `start` to the line that ends with `end`. They count as
# shared when another text has the same words, whatever the line breaks. Anything else stays where it is.
awk -F '\t' '
function rule(title, start, end) { titles[++rules] = title; starts[rules] = start; ends[rules] = end }

function squeeze(s) {
    gsub(/[ \t\r\f]+/, " ", s)
    sub(/^ /, "", s)
    sub(/ $/, "", s)
    return s
}

# Any byte that is not a space or ASCII punctuation counts, so a name in another script does too.
function has_text(s) { return s ~ /[^\t\r\f -\/:-@[-`{-~]/ }

function begins(t, i, r) { return index(squeeze(line[t, i] " " line[t, i + 1]), starts[r]) == 1 }

# The last line of the terms that begin at line i, or 0. Their words are left in `words`.
function finish(t, i, r,    j, s) {
    words = ""
    for (j = i; j <= count[t]; j++) {
        if (j > i && begins(t, j, r)) return 0
        s = squeeze(line[t, j])
        if (s != "") words = words (words == "" ? "" : " ") s
        if (length(words) >= length(ends[r]) && substr(words, length(words) - length(ends[r]) + 1) == ends[r]) return j
    }
    return 0
}

function find_terms(t,    i, j, r) {
    for (i = 1; i <= count[t]; i++)
        for (r = 1; r <= rules; r++)
            if (begins(t, i, r) && (j = finish(t, i, r))) {
                if (!((r, words) in ids)) {
                    ids[r, words] = ++terms
                    rule_of[terms] = r
                    text_of[terms] = t
                    from[terms] = i
                    to[terms] = j
                }
                term_at[t, i] = ids[r, words]
                last_line[t, i] = j
                uses[ids[r, words]]++
                i = j
                break
            }
}

function shared(t, i) { return ((t, i) in term_at) && uses[term_at[t, i]] > 1 }

# Little besides copyright lines around shared terms: the text is listed with the terms and has no section.
function is_short(t,    i, other, found) {
    for (i = 1; i <= count[t]; i++)
        if (shared(t, i)) {
            found = 1
            i = last_line[t, i]
        } else if (has_text(line[t, i]) && squeeze(line[t, i]) !~ /^Copyright /) other++
    return found && other <= 10
}

function print_section(t,    i) {
    if (name[t] != section) printf "%s\n%s\n", bar, name[t]
    section = name[t]
    printf "\n---- %s\n\n", file[t]
    for (i = 1; i <= count[t]; i++)
        if (shared(t, i)) {
            printf "[%s, printed at the end]\n", title[term_at[t, i]]
            i = last_line[t, i]
        } else print line[t, i]
    print ""
}

function print_entry(t,    i) {
    print name[t]
    if (!short[t]) print "    (in its own section above)"
    else if (!(t in listed))
        for (i = 1; i <= count[t]; i++)
            if (shared(t, i)) i = last_line[t, i]
            else if (has_text(line[t, i])) print "    " squeeze(line[t, i])
    listed[t] = 1
    print ""
}

function print_terms(id,    t, i) {
    printf "%s\n%s\n\n", bar, title[id]
    for (t = 1; t <= texts; t++)
        for (i = 1; i <= count[t]; i++)
            if (((t, i) in term_at) && term_at[t, i] == id) {
                print_entry(t)
                break
            }
    print "----\n"
    for (i = from[id]; i <= to[id]; i++) print line[text_of[id], i]
    print ""
}

BEGIN {
    bar = "================================================================================"
    rule("MIT License", "Permission is hereby granted, free of charge, to any person", "DEALINGS IN THE SOFTWARE.")
    rule("BSD License", "Redistribution and use in source and binary forms", "POSSIBILITY OF SUCH DAMAGE.")
    rule("Apache License 2.0", "Apache License Version 2.0, January 2004", "any such warranty or additional liability.")
    rule("Appendix of the Apache License 2.0", "END OF TERMS AND CONDITIONS", "limitations under the License.")
    rule("SIL Open Font License 1.1", "SIL OPEN FONT LICENSE Version 1.1", "DEALINGS IN THE FONT SOFTWARE.")
    rule("Go patent grant", "Additional IP Rights Grant (Patents)", "such litigation is filed.")
}

{
    name[++texts] = $1
    file[texts] = $2
    sub(/.*\//, "", file[texts])
    while ((got = (getline s < $2)) > 0) line[texts, ++count[texts]] = s
    if (got < 0 || !count[texts]) {
        print "cannot read the license text " $2 >"/dev/stderr"
        failed = 1
        exit 1
    }
    close($2)
    find_terms(texts)
}

END {
    if (failed) exit 1
    for (id = 1; id <= terms; id++) if (uses[id] > 1) wordings[rule_of[id]]++
    for (id = 1; id <= terms; id++) {
        r = rule_of[id]
        title[id] = titles[r]
        if (uses[id] > 1 && wordings[r] > 1) {
            wording[r]++
            title[id] = title[id] ", wording " wording[r] " of " wordings[r]
        }
    }
    for (t = 1; t <= texts; t++) if (!(short[t] = is_short(t))) print_section(t)
    for (r = 1; r <= rules; r++)
        for (id = 1; id <= terms; id++) if (rule_of[id] == r && uses[id] > 1) print_terms(id)
}' "$tmp/texts"
