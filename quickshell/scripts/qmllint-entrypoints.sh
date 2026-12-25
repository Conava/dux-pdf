#!/usr/bin/env bash
# qmllint with warnings on, through a Quickshell tooling VFS.
#   qmllint-entrypoints.sh [FILE…]   every .qml (or FILE…, relative to quickshell/); fails on any warning
#                                   outside the known Quickshell noise
# The VFS only holds modules that are imported, so qs is started once, offscreen with throwaway XDG dirs,
# on a mirror of the tree whose shell.qml imports every one of our own.
set -euo pipefail

quickshell_dir="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
own_dirs=()
for dir in Common Services Modules Widgets; do
    [[ -d "${quickshell_dir}/${dir}" ]] && own_dirs+=("${dir}")
done

qmllint_bin="${QMLLINT:-}"
if [[ -z "${qmllint_bin}" ]]; then
    for candidate in qmllint6 qmllint-qt6 /usr/lib/qt6/bin/qmllint qmllint; do
        if command -v -- "${candidate}" >/dev/null 2>&1; then
            qmllint_bin="${candidate}"
            break
        fi
    done
fi
if [[ -z "${qmllint_bin}" ]]; then
    printf 'error: qmllint (Qt 6) not found in PATH (override with QMLLINT=/path/to/qmllint)\n' >&2
    exit 127
fi
command -v qs >/dev/null 2>&1 || {
    printf 'error: qs (quickshell) is needed for the tooling VFS and is not installed\n' >&2
    exit 127
}

root="$(mktemp -d)"
pid=
cleanup() {
    if [[ -n "${pid}" ]]; then
        kill "${pid}" 2>/dev/null || true
        wait "${pid}" 2>/dev/null || true
    fi
    rm -rf -- "${root}"
}
trap cleanup EXIT

mkdir -p "${root}/tree" "${root}/run"
chmod 700 "${root}/run"
for entry in "${quickshell_dir}"/*; do
    [[ "${entry##*/}" == shell.qml ]] || ln -s "${entry}" "${root}/tree/"
done
(
    cd "${quickshell_dir}"
    printf 'import Quickshell\n'
    n=0
    while IFS= read -r dir; do
        printf 'import qs.%s as M%d\n' "${dir//\//.}" "$((n += 1))"
    done < <(find "${own_dirs[@]}" -name '*.qml' -printf '%h\n' | sort -u)
    printf 'ShellRoot {}\n'
) >"${root}/tree/shell.qml"
# Quickshell fills .qmlls.ini only when the file already exists
touch -- "${root}/tree/.qmlls.ini"

ini_value() {
    local raw
    raw="$(sed -n "s/^$1=//p" "${root}/tree/.qmlls.ini" 2>/dev/null | head -n 1)"
    raw="${raw#\"}"
    printf '%s\n' "${raw%\"}"
}

vfs_ready() {
    local build_dir f
    build_dir="$(ini_value buildDir)"
    [[ -n "${build_dir}" && -f "${build_dir}/qs/qmldir" ]] || return 1
    while IFS= read -r f; do
        [[ -e "${build_dir}/qs/${f}" ]] || return 1
    done < <(cd "${quickshell_dir}" && find "${own_dirs[@]}" -name '*.qml')
}

env -u DPDF_SOCKET -u WAYLAND_DISPLAY -u DISPLAY \
    QT_QPA_PLATFORM=offscreen DPDF_DISABLE_HOT_RELOAD=1 XDG_RUNTIME_DIR="${root}/run" \
    XDG_CONFIG_HOME="${root}/config" XDG_STATE_HOME="${root}/state" \
    XDG_CACHE_HOME="${root}/cache" XDG_DATA_HOME="${root}/data" \
    qs -p "${root}/tree" >"${root}/qs.log" 2>&1 &
pid=$!
for ((i = 0; i < 300; i++)); do
    vfs_ready && break
    kill -0 "${pid}" 2>/dev/null || break
    sleep 0.1
done
if ! vfs_ready; then
    printf 'error: qs did not build the tooling VFS; its log:\n' >&2
    cat -- "${root}/qs.log" >&2
    exit 1
fi

build_dir="$(ini_value buildDir)"
import_paths_raw="$(ini_value importPaths)"
imports=()
IFS=':' read -r -a import_paths <<< "${import_paths_raw}"
for path in "${import_paths[@]}"; do
    [[ -n "${path}" ]] && imports+=(-I "${path}")
done

# qmllint resolves the VFS symlinks to the source tree, whose directories have no qmldir, so every singleton
# of a file's own module would be unresolved. A dereferenced copy keeps each file next to its qmldir.
cp -rL "${build_dir}/qs" "${root}/qs"
cp "${quickshell_dir}/shell.qml" "${root}/qs/shell.qml"
(cd "${quickshell_dir}" && find -L "${own_dirs[@]}" DCommon -name '*.js' -exec cp --parents {} "${root}/qs/" \;)

if [[ $# -gt 0 ]]; then
    files=("$@")
else
    mapfile -t files < <(cd "${quickshell_dir}" && find shell.qml "${own_dirs[@]}" -name '*.qml')
fi

# Plain output drops warnings for files in a module, an unresolved type among them; JSON has them all.
report="${root}/report.json"
(cd "${root}/qs" && "${qmllint_bin}" --ignore-settings -I "${root}" "${imports[@]}" --json "${report}" "${files[@]}" >/dev/null 2>&1) || true
[[ -s "${report}" ]] || { printf 'error: qmllint wrote no report\n' >&2; exit 1; }
# a report that doesn't parse, or doesn't cover every file, fails here instead of passing as "no warnings"
python3 - "${report}" "${#files[@]}" >"${root}/warnings.txt" <<'PY'
import json, sys
report = json.load(open(sys.argv[1]))
if len(report["files"]) != int(sys.argv[2]):
    sys.exit(f"error: qmllint reported {len(report['files'])} of {sys.argv[2]} files")
for f in report["files"]:
    for w in f.get("warnings", []):
        if w.get("type") in ("warning", "critical"):
            print(f"Warning: {f['filename']}:{w.get('line', 0)}: {w['message']} [{w.get('id', '')}]")
PY
# known noise: Quickshell's own type info, not our code
output="$(grep -v 'not declared as singleton in qmldir' "${root}/warnings.txt" |
    grep -v 'Member "\(width\|height\)" not found on type "QuickshellScreenInfo"' |
    grep -v 'incomplete type "FileViewAdapter"' || true)"
if [[ -n "${output}" ]]; then
    printf '%s\n' "${output}"
    printf 'lint-qml: FAIL (%d files, warnings on)\n' "${#files[@]}" >&2
    exit 1
fi
printf 'lint-qml: PASS (%d files, warnings on)\n' "${#files[@]}"
