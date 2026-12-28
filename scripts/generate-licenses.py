#!/usr/bin/env python3
# Generates mygoui/about/licenses.json: the license records of every
# dependency distributed with the built application. Go third-party modules
# (statically linked into the binary) and frontend production packages
# (bundled into the shipped JavaScript) are both included; dev-only
# tooling is not.
#
# The output is committed to the repository as a go:embed input. CI
# re-runs this script and fails when the committed file drifts.
#
# The Go module set is the union of all release target platforms below:
# `go list -deps` only reports the modules of its target platform, and
# platform-gated dependencies (e.g. golang.org/x/image, referenced from
# linux/windows platform files of the UI layer) would be missing when the
# script runs on a darwin machine, drifting from the CI-generated file.
import json
import os
import re
import subprocess
import sys
from collections import deque
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
# Node's `new URL("..", import.meta.url)` keeps a trailing slash; a string
# prefix compare against it is what bounds resolvePackage's upward walk.
REPO_PREFIX = str(REPO_ROOT) + os.sep

# goListTemplate makes go list emit "path|version|dir" per package; main
# workspace modules appear with an empty version and are filtered out.
GO_LIST_TEMPLATE = (
    "{{if .Module}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}"
)

# License file names probed for license texts, in preference order
# (matched case-insensitively).
LICENSE_FILE_CANDIDATES = [
    "license",
    "license.md",
    "license.txt",
    "licence",
    "licence.md",
    "licence.txt",
    "copying",
    "copying.md",
    "copying.txt",
]

# Platforms the release pipeline cross-compiles for (darwin ships a
# universal binary built from arm64); the license data must cover their
# union. CGO is disabled explicitly because go list running on a matching
# host platform would otherwise keep it enabled, unlike the cross builds.
GO_TARGET_PLATFORMS = [
    ("linux", "amd64"),
    ("darwin", "arm64"),
    ("windows", "amd64"),
]

KIND_ORDER = ["go", "frontend"]


class GenerationError(Exception):
    """A fatal, expected failure while generating the license data."""


def read_text(path):
    # Read raw bytes so CRLF sequences stay intact for detectSpdx, exactly
    # like Node's readFileSync(..., "utf8").
    return Path(path).read_bytes().decode("utf-8")


def replace_crlf(text):
    # Normalize \r\n and lone \r to \n for the stored license text.
    return re.sub(r"\r\n?", "\n", text)


def normalize_text(text):
    # Collapse whitespace runs to single spaces, trim, and lowercase, so
    # license signature matching survives formatting differences.
    return re.sub(r"\s+", " ", text).strip().lower()


def detect_spdx(text, fallback):
    # Classify a license text as an SPDX identifier. An explicit
    # SPDX-License-Identifier line wins; otherwise well-known signatures are
    # matched, most specific first; otherwise the caller's fallback is
    # returned. JS split("\n", 10) caps the result at 10 elements, i.e. the
    # first ten lines; Python split("\n")[:10] is the exact equivalent.
    for line in text.split("\n")[:10]:
        match = re.search(r"SPDX-License-Identifier:\s*(.+)", line)
        if match:
            return match.group(1).strip()

    normalized = normalize_text(text)

    def has(needle):
        return needle in normalized

    if has("apache license") and has("version 2.0, january 2004"):
        return "Apache-2.0"
    if has("mozilla public license") and has("2.0"):
        return "MPL-2.0"
    if has("the author disclaims all warranties") or has("bsd zero clause"):
        return "0BSD"
    if has("the unlicense") or has("anyone is free to copy, modify, publish"):
        return "Unlicense"
    if has("and isc disclaims all warranties") or has(
        "permission to use, copy, modify, and/or distribute this software for any purpose with or without fee"
    ):
        return "ISC"
    if has("permission is hereby granted, free of charge"):
        return "MIT"
    if has("redistribution and use in source and binary forms"):
        return "BSD-3-Clause" if has("may be used to endorse or promote") else "BSD-2-Clause"
    return fallback


def compare_entries(entry):
    # Sort key ordering entries by kind (Go modules first), then name, then
    # version. Plain code-point comparisons keep the output deterministic
    # across platforms; never switch to locale-aware collation.
    return (KIND_ORDER.index(entry["kind"]), entry["name"], entry["version"])


def find_license_file(directory):
    # Return the path of the license file inside directory, probing the
    # candidate names case-insensitively; raises when none is found.
    present = os.listdir(directory)
    for candidate in LICENSE_FILE_CANDIDATES:
        for name in present:
            if name.lower() == candidate:
                return os.path.join(directory, name)
    raise GenerationError(f"no license file found in {directory}")


def collect_go_modules():
    # List every third-party Go module linked into any release build: run
    # go list once per release target platform and union the results by
    # module path, since a single run only covers that platform.
    entries = {}
    seen_versions = {}
    for goos, goarch in GO_TARGET_PLATFORMS:
        env = dict(os.environ, GOOS=goos, GOARCH=goarch, CGO_ENABLED="0")
        result = subprocess.run(
            ["go", "list", "-deps", "-f", GO_LIST_TEMPLATE, "all"],
            cwd=REPO_ROOT,
            capture_output=True,
            text=True,
            env=env,
        )
        if result.returncode != 0:
            raise GenerationError(
                f"go list failed for {goos}/{goarch}: {result.stderr.strip()}"
            )

        for line in result.stdout.split("\n"):
            if not line:
                continue
            parts = line.split("|")
            if len(parts) != 3:
                raise GenerationError(f"unexpected go list line: {line}")
            module_path, version, module_dir = parts
            # Main workspace modules carry an empty version; first-party paths
            # are skipped defensively even though the version rule excludes them.
            if not version or module_path.startswith("github.com/sdttttt/ressu"):
                continue
            if module_path in entries:
                # Platforms normally agree on the module set; keep the first
                # copy and warn if they ever disagree on a version.
                if seen_versions[module_path] != version:
                    print(
                        f"module {module_path} resolves to both "
                        f"{seen_versions[module_path]} and {version}; "
                        f"keeping {seen_versions[module_path]}",
                        file=sys.stderr,
                    )
                continue
            seen_versions[module_path] = version
            text = read_text(find_license_file(module_dir))
            entries[module_path] = {
                "kind": "go",
                "name": module_path,
                "version": version,
                "license": detect_spdx(text, "Unknown"),
                "url": f"https://pkg.go.dev/{module_path}@{version}",
                "text": replace_crlf(text),
            }
    return list(entries.values())


def resolve_package(from_dir, name):
    # Find the installed directory of a package name, walking up through
    # node_modules levels from from_dir; returns None when the package is
    # not installed (optional for peerDependencies edges).
    current = from_dir
    while True:
        candidate = os.path.join(current, "node_modules", name)
        if os.path.exists(candidate):
            return candidate
        parent = os.path.dirname(current)
        if parent == current or not current.startswith(REPO_PREFIX):
            return None
        current = parent


def package_license_field(manifest, name):
    # Extract the license declaration of an npm package; missing or
    # placeholder declarations abort the generation.
    raw = manifest.get("license")
    if isinstance(raw, str):
        value = raw
    else:
        value = str((raw or {}).get("type") or "")
    normalized = value.replace("(", "").replace(")", "").strip()
    if not normalized or normalized.upper() == "UNLICENSED":
        raise GenerationError(f"package {name} declares no license")
    return normalized


def package_repository_url(manifest, name):
    # Derive a browsable URL from an npm package manifest.
    repository = manifest.get("repository")
    if isinstance(repository, str):
        url = repository
    else:
        url = str((repository or {}).get("url") or "")
    if url.startswith("git+"):
        url = url[len("git+"):]
    if url.startswith("github:"):
        url = "https://github.com/" + url[len("github:"):]
    if url.startswith("git://"):
        url = "https://" + url[len("git://"):]
    if url.endswith(".git"):
        url = url[: -len(".git")]
    if not url.startswith("http"):
        url = f"https://www.npmjs.com/package/{name}"
    return url


def collect_frontend_packages():
    # Walk the production dependency graph of the root package.json
    # (dependencies plus resolvable peerDependencies) and record each
    # package's license text from node_modules.
    root_manifest = json.loads(read_text(REPO_ROOT / "package.json"))
    queue = deque(
        (name, str(REPO_ROOT))
        for name in sorted(root_manifest.get("dependencies") or {})
    )

    entries = []
    resolved = {}
    while queue:
        name, from_dir = queue.popleft()
        package_dir = resolve_package(from_dir, name)
        if package_dir is None:
            raise GenerationError(f"cannot resolve package {name} from {from_dir}")
        manifest = json.loads(read_text(os.path.join(package_dir, "package.json")))
        version = str(manifest.get("version") or "")
        key = f"{name}@{version}"
        seen = resolved.get(key)
        if seen is not None:
            # Diamond dependencies are normal; a conflicting directory for
            # the same name@version is a resolution error.
            if seen != package_dir:
                raise GenerationError(f"package {key} resolves to conflicting directories")
            continue
        resolved[key] = package_dir

        text = read_text(find_license_file(package_dir))
        entries.append(
            {
                "kind": "frontend",
                "name": name,
                "version": version,
                "license": detect_spdx(text, package_license_field(manifest, name)),
                "url": package_repository_url(manifest, name),
                "text": replace_crlf(text),
            }
        )

        for edge in ("dependencies", "peerDependencies"):
            for dependency in sorted(manifest.get(edge) or {}):
                # Mandatory edges must resolve; a peer edge is followed only
                # when the peer is actually installed.
                if edge == "peerDependencies" and resolve_package(package_dir, dependency) is None:
                    continue
                queue.append(
                    (
                        dependency,
                        os.path.dirname(os.path.join(package_dir, "package.json")),
                    )
                )
    return entries


def main():
    # Collect both sides, validate the result, and write the embed file.
    entries = collect_go_modules() + collect_frontend_packages()

    problems = []
    seen = set()
    for entry in entries:
        if (
            not entry["name"]
            or not entry["version"]
            or not entry["license"]
            or not entry["url"]
            or not entry["text"].strip()
        ):
            problems.append(f"entry {entry['name']} has an empty required field")
        if entry["kind"] not in KIND_ORDER:
            problems.append(f"entry {entry['name']} has unknown kind {entry['kind']}")
        key = f"{entry['name']}@{entry['version']}"
        if key in seen:
            problems.append(f"duplicate entry {key}")
        seen.add(key)
    if problems:
        for problem in problems:
            print(problem, file=sys.stderr)
        sys.exit(1)

    entries.sort(key=compare_entries)
    output = REPO_ROOT / "mygoui" / "about" / "licenses.json"
    payload = {"version": 1, "entries": entries}
    # ensure_ascii=False mirrors JSON.stringify, which emits non-ASCII
    # characters verbatim; the trailing newline matches the TS writer too.
    output.write_text(
        json.dumps(payload, indent=2, ensure_ascii=False) + "\n",
        encoding="utf-8",
    )
    print(f"wrote {len(entries)} license entries to {output.relative_to(REPO_ROOT)}")


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
