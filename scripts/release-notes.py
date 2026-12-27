#!/usr/bin/env python3
# Generates the GitHub Release body for a release tag: everything since the
# previous tag, grouped by Conventional Commit type. This is the logic of
# the "Write release notes" step in .github/workflows/ci.yml, extracted into
# a readable, testable Python script (stdlib only).
#
# Usage:
#   python3 scripts/release-notes.py --tag v26.11.8 --repo sdttttt/ressu \
#       [--output release-notes.md]
import argparse
import re
import subprocess
import sys

# Conventional Commit type -> release notes section; anything unrecognized
# (or an unparseable subject) lands in Other as the verbatim subject line.
TYPE_TO_SECTION = {
    "feat": "Features",
    "fix": "Bug Fixes",
    "perf": "Performance",
    "refactor": "Refactoring",
    "docs": "Documentation",
    "chore": "Internal",
    "style": "Internal",
    "test": "Internal",
    "ci": "Internal",
    "build": "Internal",
}

SECTION_ORDER = [
    "Features",
    "Bug Fixes",
    "Performance",
    "Refactoring",
    "Documentation",
    "Internal",
    "Other",
]

# Shown when a range has no presentable commits at all.
PLACEHOLDER = "- 维护性更新。"


def run_git(arguments):
    # Run git, aborting with git's stderr when it fails (mirrors the shell
    # step's set -e / pipefail behavior for the git log pipeline).
    result = subprocess.run(["git"] + arguments, capture_output=True, text=True)
    if result.returncode != 0:
        message = result.stderr.strip()
        if message:
            print(message, file=sys.stderr)
        sys.exit(result.returncode)
    return result.stdout


def parse_subject(subject):
    # Split "type(scope): description" into (type, scope, description, valid)
    # without regex capture groups, mirroring the original awk logic:
    # the leading run of [A-Za-z0-9_] is the type; a valid subject then has
    # either "(scope): " or ": " immediately after it.
    match = re.match(r"[A-Za-z0-9_]+", subject)
    if not match:
        return "", "", "", False
    commit_type = match.group(0)
    rest = subject[match.end():]
    if rest.startswith("("):
        close = rest.find(")")
        if (
            close != -1
            and close + 1 < len(rest)
            and rest[close + 1] == ":"
            and close + 2 < len(rest)
            and rest[close + 2] == " "
        ):
            return commit_type, rest[1:close], rest[close + 3:], True
        return commit_type, "", "", False
    if rest.startswith(": "):
        return commit_type, "", rest[2:], True
    return commit_type, "", "", False


def is_filtered_release_chore(commit_type, scope, description):
    # Release housekeeping commits ("chore: release x", "chore(release):
    # prepare y") are excluded from the notes; other chores stay.
    if commit_type != "chore":
        return False
    if scope not in ("", "release"):
        return False
    return description.startswith("release") or description.startswith("prepare")


def format_entry(subject, commit_type, scope, description, valid, repo, short_hash, full_hash):
    # One markdown bullet. Unparseable subjects, and valid ones whose type is
    # unknown, keep their verbatim text under Other; otherwise the type
    # prefix is dropped and a scope is carried when present.
    link = f"([{short_hash}](https://github.com/{repo}/commit/{full_hash}))"
    section = TYPE_TO_SECTION.get(commit_type) if valid else None
    if section is None:
        return "Other", f"- {subject} {link}"
    if scope:
        return section, f"- **{scope}:** {description} {link}"
    return section, f"- {description} {link}"


def collect_sections(commit_lines, repo):
    # Turn `git log --pretty=format:'%s%x09%h%x09%H'` output into
    # {section: [bullet, ...]} in commit order, like the awk program did.
    sections = {}
    for line in commit_lines.split("\n"):
        parts = line.split("\t")
        if len(parts) < 3:
            continue
        subject = "\t".join(parts[:-2])
        short_hash, full_hash = parts[-2], parts[-1]

        commit_type, scope, description, valid = parse_subject(subject)
        if valid and is_filtered_release_chore(commit_type, scope, description):
            continue

        section, bullet = format_entry(
            subject, commit_type, scope, description, valid, repo, short_hash, full_hash
        )
        sections.setdefault(section, []).append(bullet)
    return sections


def render_notes(sections):
    # Render sections in the fixed order, each as a "### Section" heading,
    # a blank line, and its bullets; sections are separated by blank lines.
    blocks = []
    for section in SECTION_ORDER:
        bullets = sections.get(section)
        if not bullets:
            continue
        blocks.append(f"### {section}\n\n" + "\n".join(bullets))
    return "\n\n".join(blocks)


def write_release_notes(output_path, sections):
    # The file is always "## What's Changed", a blank line, the rendered
    # sections (or the placeholder), and a trailing blank line.
    body = render_notes(sections)
    if not body:
        body = PLACEHOLDER
    with open(output_path, "w", encoding="utf-8") as handle:
        handle.write(f"## What's Changed\n\n{body}\n\n")


def main():
    parser = argparse.ArgumentParser(
        description="Generate GitHub release notes from Conventional Commits."
    )
    parser.add_argument("--tag", required=True, help="release tag to describe, e.g. v26.11.8")
    parser.add_argument("--repo", required=True, help="GitHub owner/name, e.g. sdttttt/ressu")
    parser.add_argument(
        "--output",
        default="release-notes.md",
        help="output file path (default: release-notes.md)",
    )
    arguments = parser.parse_args()
    tag = arguments.tag

    verification = subprocess.run(
        ["git", "rev-parse", "-q", "--verify", f"refs/tags/{tag}"],
        capture_output=True,
        text=True,
    )
    if verification.returncode != 0:
        print(f"tag {tag} not found in this checkout", file=sys.stderr)
        sys.exit(1)

    # Previous tag: the closest tag on the commit before this one; an empty
    # result (first release ever) makes the whole tag the range.
    described = subprocess.run(
        ["git", "describe", "--tags", "--abbrev=0", f"{tag}^"],
        capture_output=True,
        text=True,
    )
    previous = described.stdout.strip() if described.returncode == 0 else ""
    commit_range = f"{previous}..{tag}" if previous else tag

    # One commit per line: subject, short hash, full hash, tab-separated.
    commit_lines = run_git(
        ["log", "--no-merges", "--pretty=format:%s%x09%h%x09%H", commit_range]
    )
    sections = collect_sections(commit_lines, arguments.repo)
    write_release_notes(arguments.output, sections)


if __name__ == "__main__":
    main()
