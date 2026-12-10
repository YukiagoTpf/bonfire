"""Check the Swift typography rules in design-system.md sections 3.1 and 3.2."""

from collections import Counter
from pathlib import Path
import re
import sys


APPLE = Path(__file__).resolve().parents[1]
SOURCE_DIRS = ("Bonfire", "Shared", "Notify", "Widgets")
ALLOWLIST = Path(__file__).with_name("typography-allowlist.tsv")
MODIFIERS = re.compile(
    r"\.\s*(?:font\s*\(\s*\.\s*system\s*\(\s*size\s*:"
    r"|bold\s*\(\s*\)"
    r"|fontWeight\s*\(\s*\.\s*(?:bold|semibold)\s*\))"
)


def main():
    allowed = Counter()
    for line in ALLOWLIST.read_text(encoding="utf-8").splitlines():
        if line.strip() and not line.startswith("#"):
            path, source, _reason = line.split("\t")
            allowed[path, source] += 1

    matches = 0
    violations = 0
    for directory in SOURCE_DIRS:
        for path in sorted((APPLE / directory).rglob("*.swift")):
            relative = path.relative_to(APPLE).as_posix()
            source = path.read_text(encoding="utf-8")
            # Keep newlines and source offsets for diagnostics. The allowlist
            # follows the source text so moving an unchanged call is harmless.
            code = re.sub(r"(?m)^\s*//[^\n]*", lambda m: re.sub(r"[^\n]", " ", m[0]), source)
            for match in MODIFIERS.finditer(code):
                start = source.rfind("\n", 0, match.start()) + 1
                end = source.find("\n", match.end())
                snippet = " ".join(source[start : end if end != -1 else len(source)].split())
                key = (relative, snippet)
                if allowed[key]:
                    allowed[key] -= 1
                    matches += 1
                else:
                    line = source.count("\n", 0, match.start()) + 1
                    print(f"{relative}:{line}: use a Dynamic Type style and an allowed weight: {snippet}", file=sys.stderr)
                    violations += 1

    for (path, snippet), count in allowed.items():
        if count:
            print(f"typography-allowlist.tsv: remove unused exception in {path}: {snippet}", file=sys.stderr)
            violations += count

    if violations:
        return 1
    print(f"iOS typography check passed ({matches} allowlisted calls)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
