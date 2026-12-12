"""Exercise the parity/validity guard without copying workflow policy."""
import pathlib
import shutil
import subprocess
import sys
import tempfile

root = pathlib.Path(__file__).resolve().parent.parent
checker = root / "scripts/check-skills.py"

with tempfile.TemporaryDirectory() as temporary:
    base = pathlib.Path(temporary) / "base"
    for tree in (".agents", ".claude"):
        for source in (root / tree / "skills").glob("*/SKILL.md"):
            target = base / source.relative_to(root)
            target.parent.mkdir(parents=True, exist_ok=True)
            role = source.parent.name
            target.write_text(f"---\nname: {role}\ndescription: Handles a Chuck role.\n---\n\n# Role\n\nFollow the role instructions.\n")

    def check(tree, diagnostic=None):
        result = subprocess.run([sys.executable, str(checker), str(tree)], capture_output=True, text=True)
        assert (result.returncode != 0) == bool(diagnostic), result.stderr
        if diagnostic:
            assert diagnostic in result.stderr, result.stderr

    check(base)
    extra = base / ".claude/skills/extra/SKILL.md"
    extra.parent.mkdir()
    extra.write_text("---\nname: extra\ndescription: Another role.\n---\nInstructions.\n")
    check(base, ".agents/skills/extra/SKILL.md: skill is missing")
    extra.unlink()
    for name, replacement, diagnostic in (
        ("identity", "---\nname: other\n---\nInstructions.\n", "invalid role frontmatter"),
        ("description", "---\nname: work\ndescription: \"\"\n---\nInstructions.\n", "description is missing"),
        ("empty", "---\nname: work\ndescription: A role.\n---\n# Role\n", "role instructions are empty"),
        ("parity", "Different instructions.\n", "Claude and Codex skills differ"),
        ("missing", None, "skill is missing"),
    ):
        tree = pathlib.Path(temporary) / name
        shutil.copytree(base, tree)
        path = tree / ".agents/skills/work/SKILL.md"
        if replacement is None:
            path.unlink()
        else:
            path.write_text(replacement)
        check(tree, diagnostic)
