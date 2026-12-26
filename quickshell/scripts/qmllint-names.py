"""usage: qmllint-names.py QMLDOM DIR FILE... -- QMLLINT ARG...

Runs qmllint on FILEs in DIR, a copy that is changed, and prints its warnings. It makes up for two gaps:
- A const or let in a function inside a function makes qmllint skip the code of the whole file, without a word. They
  become var.
- It never looks into functions inside functions, nor at what follows something it doesn't know the type of. So every
  name that code takes from outside is also given to a property of the object around it, which is always checked: for
  "x => Logic.step(x)" that is "readonly property var probe1: Logic.step".
"""
import json
import re
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ElementTree
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

FUNCTIONS = {"FunctionExpression", "FunctionDeclaration"}
SCOPES = FUNCTIONS | {"Block", "ForStatement", "ForEachStatement", "CaseBlock", "Catch"}
VAR = "1"
PROBE = "readonly property var probe"
ABOUT_NAMES = {"unqualified", "missing-property"}
CANARY = "undefinedOnPurpose"


def children(node):
    """The dump has every child in a <Node> of its own."""
    return [child for wrapper in node for child in wrapper]


def position(token):
    return [int(number) for number in re.match(r"off:(\d+) len:\d+ l:(\d+)", token).groups()]


def syntax_tree(qmldom, path):
    dump = subprocess.run([qmldom, "--dump-ast", path], capture_output=True, encoding="utf-8", check=True).stdout
    # These stand in the dump as in the source, which isn't valid XML.
    return ElementTree.fromstring(re.sub(r' (value|rawValue|pattern)="(?:\\.|[^"\\])*"', "", dump, flags=re.S))[0]


def declared(scope):
    names = set()

    def collect(node, nested):
        for child in children(node):
            if child.get("bindingIdentifier") and (not nested or child.get("scope") == VAR):
                names.add(child.get("bindingIdentifier"))
            if child.tag == "FunctionDeclaration" and not nested:
                names.add(child.get("name"))
            if child.tag not in FUNCTIONS:
                collect(child, nested or child.tag in SCOPES)

    collect(scope, False)
    return names


def body(node):
    """Where the object ends, None for one like "anchors { ... }", whose names belong to the object around it."""
    parts = children(node)
    if node.tag == "UiObjectDefinition":
        name = parts[0]
        while children(name):
            name = children(name)[0]
        if name.get("name")[0].islower():
            return None
    elif node.tag != "UiObjectBinding":
        return None
    return position(parts[-1].get("rbraceToken"))[0]


def member_chain(node):
    """(["root", "width"], line) for root.width, None when it doesn't start with a name."""
    if node.tag == "IdentifierExpression":
        return [node.get("name")], position(node.get("identifierToken"))[1]
    found = member_chain(children(node)[0]) if node.tag == "FieldMemberExpression" else None
    return found and (found[0] + [node.get("name")], found[1])


def is_id(node):
    return node.tag == "UiScriptBinding" and children(node)[0].get("name") == "id"


def outside_names(tree):
    """{end of an object: {name with members: line}}"""
    names = {}

    def collect(node, end, scopes):
        if inner := body(node):
            end = inner
            names[end] = {}
        if node.tag in SCOPES:
            scopes = [*scopes, declared(node)]
        found = member_chain(node)
        if not found:
            for child in children(node):
                if not is_id(node):
                    collect(child, end, scopes)
        elif found[0][0] != "arguments" and not any(found[0][0] in scope for scope in scopes):
            names[end].setdefault(".".join(found[0]), found[1])

    collect(tree, None, [])
    return names


def prepare(qmldom, path):
    """Changes the file, and returns {line: (its line in the original, the name if it is a probe)}."""
    names = outside_names(syntax_tree(qmldom, path))
    # Only a file whose code is checked gets the warning about this one.
    names[max(names)][CANARY] = 0
    source = re.sub(r"\b(const|let)\b", lambda word: "var".ljust(len(word[0])), path.read_text(encoding="utf-8"))
    # the offsets count UTF-16 units
    units, parts, at, probes = source.encode("utf-16-le"), [], 0, []
    for end in sorted(names):
        parts.append(units[2 * at : 2 * end].decode("utf-16-le"))
        for name, line in names[end].items():
            parts.append(f"\n{PROBE}{len(probes)}: {name}")
            probes.append((line, name))
        parts.append("\n")
        at = end
    parts.append(units[2 * at :].decode("utf-16-le"))
    changed = "".join(parts)
    path.write_text(changed, encoding="utf-8")
    origin, line, after_probe = {}, 0, False
    for number, content in enumerate(changed.split("\n"), 1):
        is_probe = content.startswith(PROBE)
        if is_probe:
            origin[number] = probes[int(content[len(PROBE) :].split(":")[0])]
        else:
            # the rest of the line that the probes stand in
            line += not after_probe
            origin[number] = line, None
        after_probe = is_probe
    return origin


def main():
    qmldom, folder, *rest = sys.argv[1:]
    files, qmllint = rest[: rest.index("--")], rest[rest.index("--") + 1 :]
    originals = {file: Path(folder, file).read_text(encoding="utf-8").split("\n") for file in files}
    with ThreadPoolExecutor(8) as pool:
        origins = dict(zip(files, pool.map(lambda file: prepare(qmldom, Path(folder, file)), files)))
    with tempfile.NamedTemporaryFile(suffix=".json") as report:
        # Plain output drops warnings for files in a module, an unresolved type among them; JSON has them all.
        subprocess.run([*qmllint, "--json", report.name, *files], cwd=folder, capture_output=True)
        results = {result["filename"]: result["warnings"] for result in json.load(report)["files"]}
    unchecked = []
    for file in files:
        lines = {}
        for warning in results.get(file, []):
            line, name = origins[file].get(warning.get("line"), (0, None))
            category = warning.get("id", "")
            # the rest is about the changes made here: probes, and const as var
            if name:
                ours = category not in ABOUT_NAMES
            else:
                ours = category == "block-scope-var-declaration" and not re.search(r"\bvar\b", originals[file][line - 1])
            if warning["type"] in ("warning", "critical") and not ours and not warning["message"].startswith("Note: "):
                lines.setdefault((line, warning["message"], category), name)
        if not any(name == CANARY for name in lines.values()):
            unchecked.append(file)
        for (line, message, category), name in sorted(lines.items(), key=lambda entry: entry[0]):
            if name != CANARY:
                print(f"Warning: {file}:{line}: {message}{f' ({name})' if name else ''} [{category}]")
    if unchecked:
        sys.exit(f"error: qmllint didn't check the code in {', '.join(unchecked)}")


main()
