"""Exercise scaffolding without touching an operator's board."""
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


class BoardHelpersTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp(prefix="t250-board-test-"))
        self.plugin = self.root / "plugin"
        shutil.copytree(Path(__file__).resolve().parents[1], self.plugin,
                        ignore=shutil.ignore_patterns("__pycache__", "*.pyc"))
        self.target = self.root / "board"

    def run_helper(self, name):
        return subprocess.run(["bash", str(self.plugin / "scripts" / name), str(self.target)],
                              capture_output=True, text=True)

    def test_unknown_profile_is_untouched(self):
        (self.target / "cards").mkdir(parents=True)
        (self.target / "scripts").mkdir()
        validator = self.target / "scripts/validate_cards.py"
        validator.write_text("# operator validator\n")
        before = sorted(p.relative_to(self.target) for p in self.target.rglob("*"))
        result = self.run_helper("upgrade-board.sh")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(validator.read_text(), "# operator validator\n")
        self.assertEqual(sorted(p.relative_to(self.target) for p in self.target.rglob("*")), before)

    def test_customized_script_is_preserved(self):
        self.assertEqual(self.run_helper("bootstrap-board.sh").returncode, 0)
        validator = self.target / "scripts/validate_cards.py"
        original = validator.read_text() + "\n# local customization\n"
        validator.write_text(original)
        self.run_helper("upgrade-board.sh")
        self.assertEqual(validator.read_text(), original)

    def test_bootstrap_excludes_caches_and_does_not_init_git(self):
        subprocess.run(["git", "init", "--quiet", str(self.root)], check=True)
        cache = self.plugin / "templates/board/scripts/__pycache__"
        cache.mkdir()
        (cache / "example.pyc").write_bytes(b"cache")
        self.assertEqual(self.run_helper("bootstrap-board.sh").returncode, 0)
        self.assertFalse((self.target / "scripts/__pycache__").exists())
        self.assertFalse((self.target / ".git").exists())

    def test_nonempty_target_is_untouched(self):
        self.target.mkdir()
        (self.target / "keep").write_text("operator data")
        self.assertNotEqual(self.run_helper("bootstrap-board.sh").returncode, 0)
        self.assertEqual(list(self.target.iterdir()), [self.target / "keep"])


if __name__ == "__main__":
    unittest.main()
