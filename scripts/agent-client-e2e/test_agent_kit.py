"""Offline regression tests for the public connection kit. No model is needed."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import zipfile

ROOT = Path(__file__).resolve().parents[2]
KIT = ROOT / "web/public/agent-kit"


class AgentKitTest(unittest.TestCase):
    def test_archive_matches_sources(self):
        files = {
            "README.md",
            "llms.txt",
            "claude-code.mcp.json",
            "codex.config.toml",
            "yaji/SKILL.md",
            "yaji/showcase.py",
        }
        with zipfile.ZipFile(KIT / "yaji-agent-kit.zip") as archive:
            self.assertCountEqual(archive.namelist(), files)
            for filename in files:
                self.assertEqual(archive.read(filename), (KIT / filename).read_bytes())
        self.assertEqual((KIT / "llms.txt").read_bytes(), (KIT.parent / "llms.txt").read_bytes())

    def test_local_review(self):
        with tempfile.TemporaryDirectory() as folder:
            base = Path(folder)
            before, after, out = base / "before.txt", base / "after.txt", base / "review"
            before.write_text("<script>1</script>", encoding="utf-8")
            after.write_text("甲 & 乙", encoding="utf-8")
            cmd = [
                sys.executable,
                KIT / "yaji/showcase.py",
                "--headline",
                "<标题>",
                "--before",
                before,
                "--out",
                out,
            ]
            self.assertNotEqual(subprocess.run(cmd, capture_output=True).returncode, 0)
            self.assertFalse(out.exists())
            cmd += ["--after", after, "--image", ROOT / "backend/internal/seed/postcard.jpg"]
            subprocess.run(cmd, check=True)
            html = (out / "review.html").read_text(encoding="utf-8")
            self.assertNotIn("<script>", html)
            for text in [
                "&lt;标题&gt;",
                "&lt;script&gt;",
                "甲 &amp; 乙",
                "data:image/jpeg;base64,",
            ]:
                self.assertIn(text, html)
            data = json.loads((out / "creation.json").read_text(encoding="utf-8"))
            self.assertEqual(
                data,
                {
                    "showcase": {
                        "headline": "<标题>",
                        "before": "<script>1</script>",
                        "after": "甲 & 乙",
                    }
                },
            )
            self.assertNotEqual(subprocess.run(cmd, capture_output=True).returncode, 0)


if __name__ == "__main__":
    unittest.main()
