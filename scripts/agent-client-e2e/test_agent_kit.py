"""Offline regression tests for the public connection kit. No model is needed."""

import hashlib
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
            "contract-examples.json",
            "llms.txt",
            "claude-code.mcp.json",
            "codex.config.toml",
            "yaji/SKILL.md",
            "yaji/showcase.py",
            "yaji/cover-art.mjs",
        }
        with zipfile.ZipFile(KIT / "yaji-agent-kit.zip") as archive:
            self.assertCountEqual(archive.namelist(), files)
            for filename in files:
                self.assertEqual(archive.read(filename), (KIT / filename).read_bytes())
        self.assertEqual((KIT / "llms.txt").read_bytes(), (KIT.parent / "llms.txt").read_bytes())

    def test_reviewed_cover_matches_file(self):
        with tempfile.TemporaryDirectory() as folder:
            base = Path(folder)
            photo = ROOT / "backend/internal/seed/postcard.jpg"
            cmd = [
                sys.executable,
                KIT / "yaji/showcase.py",
                "--title",
                "城市漫步",
                "--headline",
                "沿河走一走",
                "--out",
                base / "review",
            ]
            for extra in [
                ["--image", photo, "--path", "../image.jpg"],
                ["--image", photo, "--cover", "city"],
                ["--cover", "unknown"],
                ["--image", KIT / "README.md"],
            ]:
                self.assertNotEqual(subprocess.run(cmd + extra, capture_output=True).returncode, 0)
                self.assertFalse((base / "review").exists())
            subprocess.run(cmd + ["--image", photo, "--path", "assets/image.jpg"], check=True)
            params = json.loads((base / "review/cover.json").read_text())
            self.assertEqual(
                params,
                {
                    "path": "assets/image.jpg",
                    "sha256": "sha256:" + hashlib.sha256(photo.read_bytes()).hexdigest(),
                },
            )
            cmd[-1] = base / "template"
            subprocess.run(cmd + ["--cover", "city"], check=True)
            self.assertEqual(
                json.loads((base / "template/cover.json").read_text()), {"cover": "city"}
            )
            html = (base / "template/review.html").read_text(encoding="utf-8")
            self.assertIn((KIT / "yaji/cover-art.mjs").read_text(encoding="utf-8"), html)
            for label in ["发现页", "分享卡片", "宽屏主图"]:
                self.assertIn(label, html)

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
                "--out",
                out,
            ]
            first = ["--example", "<记录>", before, after]
            for args in (first[:-1], first * 2, first * 5, ["--example", "x" * 25, before, after]):
                self.assertNotEqual(subprocess.run(cmd + args, capture_output=True).returncode, 0)
                self.assertFalse(out.exists())
            cmd += first + [
                "--example",
                "另一组",
                after,
                before,
                "--image",
                ROOT / "backend/internal/seed/postcard.jpg",
            ]
            subprocess.run(cmd, check=True)
            html = (out / "review.html").read_text(encoding="utf-8")
            self.assertFalse((out / "cover.json").exists())
            self.assertNotIn("<script>", html)
            for text in [
                "&lt;标题&gt;",
                "1 · &lt;记录&gt;",
                "2 · 另一组",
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
                        "examples": [
                            {"label": "<记录>", "before": "<script>1</script>", "after": "甲 & 乙"},
                            {"label": "另一组", "before": "甲 & 乙", "after": "<script>1</script>"},
                        ],
                    }
                },
            )
            self.assertNotEqual(subprocess.run(cmd, capture_output=True).returncode, 0)


if __name__ == "__main__":
    unittest.main()
