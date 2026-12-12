"""Check that the two providers expose identical, valid role skills."""
import pathlib
import re
import sys

root = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else pathlib.Path(__file__).resolve().parent.parent
errors = []
providers = (".agents", ".claude")
roles = {
    "work", "review", "fix", "usability-review", "design-feature",
    "investigate-bug", "review-design", "design", "ux", "release",
    "write-tests", "architectural-review",
}
for tree in providers:
    roles.update(path.parent.name for path in (root / tree / "skills").glob("*/SKILL.md"))

for role in sorted(roles):
    copies = []
    for tree in providers:
        path = pathlib.Path(tree) / "skills" / role / "SKILL.md"
        if not (root / path).is_file():
            errors.append(f"{path}: skill is missing")
            continue
        copies.append((root / path).read_bytes())
        body = copies[-1].decode("utf-8")
        frontmatter = re.match(r"\A---\n(.*?)\n---\n", body, re.S)
        if not frontmatter or not re.search(rf"^name: {re.escape(role)}$", frontmatter[1], re.M):
            errors.append(f"{path}: invalid role frontmatter")
        else:
            description = re.search(r"^description: (.+)$", frontmatter[1], re.M)
            if not description or not description[1].strip(" \t\"'"):
                errors.append(f"{path}: description is missing")
            if not re.sub(r"^#{1,6} .+$", "", body[frontmatter.end():], flags=re.M).strip():
                errors.append(f"{path}: role instructions are empty")
    if len(copies) == 2 and copies[0] != copies[1]:
        errors.append(f"{role}: Claude and Codex skills differ")

for error in errors:
    print("skill check: " + error, file=sys.stderr)
sys.exit(bool(errors))
