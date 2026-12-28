#!/usr/bin/env python3
"""Fail a repo when invariant docs cite dead paths or removed bin commands.

Usage:
  python3 check_docs.py --repo . --docs AGENTS.md README.md [--bin-dir bin]
                        [--ban PLAN.md STATUS.md PROGRESS.md docs/ARCHITECTURE.md]

Prints one finding per line. Exit 1 if any finding.
"""

from __future__ import annotations

import argparse
import re
import sys
from pathlib import Path

DEFAULT_BAN = ("PLAN.md", "STATUS.md", "PROGRESS.md", "docs/ARCHITECTURE.md")

TICK = re.compile(r"`([^`]+)`")
MD_LINK = re.compile(r"\[[^\]]*\]\(([^)]+)\)")
# Shared-command lists: "- `wait-for`: ..."
LIST_CMD = re.compile(r"^\s*[-*]\s+`([A-Za-z][A-Za-z0-9_-]*)`:", re.MULTILINE)
SKIP_CHARS = frozenset("<>*$~")
EXAMPLE_NAMES = frozenset(
    {
        "PLAN.md",
        "STATUS.md",
        "PROGRESS.md",
        "ARCHITECTURE.md",
        "DECISIONS.md",
        "CONTRACTS.md",
        "README.md",
        "AGENTS.md",
    }
)


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", default=".")
    parser.add_argument("--docs", nargs="+", required=True, help="Invariant markdown files")
    parser.add_argument("--bin-dir", default="", help="Directory of shared commands to require")
    parser.add_argument("--ban", nargs="*", default=list(DEFAULT_BAN))
    return parser.parse_args(argv)


def extract_ticks_and_links(text: str) -> list[str]:
    found: list[str] = []
    for match in TICK.finditer(text):
        found.append(match.group(1).strip())
    for match in MD_LINK.finditer(text):
        found.append(match.group(1).strip())
    return found


def skip_token(token: str) -> bool:
    if not token or any(ch in token for ch in SKIP_CHARS):
        return True
    if "://" in token or token.startswith(("#", "mailto:", "-", "--")):
        return True
    return False


def as_repo_path(token: str) -> str | None:
    path = token.split()[0].rstrip(").,;:")
    path = path.split("#", 1)[0]
    if path.startswith("./"):
        path = path[2:]
    if not path or path.startswith("/") or ".." in path.split("/"):
        return None
    if "/" not in path:
        return None
    return path


def check(root: Path, docs: list[str], bin_dir: str, ban: list[str]) -> list[str]:
    findings: list[str] = []
    root = root.resolve()

    for banned in ban:
        if (root / banned).exists():
            findings.append(f"banned stale doc present: {banned}")

    top_dirs = {p.name for p in root.iterdir() if p.is_dir() and p.name != ".git"}
    bin_names: set[str] = set()
    if bin_dir:
        bdir = root / bin_dir
        if bdir.is_dir():
            bin_names = {p.name for p in bdir.iterdir() if p.is_file()}

    ban_set = set(ban)
    for doc in docs:
        path = root / doc
        if not path.is_file():
            findings.append(f"invariant doc missing: {doc}")
            continue
        text = path.read_text(encoding="utf-8", errors="ignore")

        if bin_dir:
            for name in LIST_CMD.findall(text):
                if name not in bin_names:
                    findings.append(f"{doc}: removed command `{name}` (missing from {bin_dir}/)")

        for token in extract_ticks_and_links(text):
            if skip_token(token):
                continue
            repo_path = as_repo_path(token)
            if not repo_path:
                continue
            if repo_path in ban_set or repo_path.split("/")[-1] in EXAMPLE_NAMES:
                continue
            first = repo_path.split("/", 1)[0]
            if first not in top_dirs:
                continue
            if not (root / repo_path).exists():
                findings.append(f"{doc}: dead path `{repo_path}`")

    return findings


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    findings = check(Path(args.repo).expanduser(), args.docs, args.bin_dir, list(args.ban))
    for line in findings:
        print(line)
    if findings:
        print(f"{len(findings)} doc-freshness finding(s)", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
