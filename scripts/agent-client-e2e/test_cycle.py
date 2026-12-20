"""Offline checks for the maintenance verdict. Never starts a model or a stack."""

import json
import unittest
from unittest.mock import patch

from cycle import ScenarioError, maintenance, publish_fix


class CycleTest(unittest.TestCase):
    def exercise(self, **overrides):
        facts = [
            dict(
                work="wk_fixture",
                old="ver_original",
                version="ver_fix",
                task="task_" + key,
                issue="iss_" + key,
                status="open",
                fixed=None,
                reason=None,
                proof=True,
                steps=["start"],
                audit=False,
            )
            for key in ("a", "b")
        ]
        prior = {"target": ["wk_fixture", "ver_original", "digest", "task_original"]}
        ops = []
        checks = []

        def phase(client, new, runner=maintenance):
            def ask(prompt):
                for value in ("wk_fixture", "ver_original", "ver_fix", "task_a", "task_b"):
                    self.assertNotIn(value, prompt)
                ops.extend(new)

            with patch("cycle.fixed_document", side_effect=lambda base, semver: {"sha256": semver}):
                runner(
                    client,
                    ask,
                    lambda: ops,
                    lambda _: json.dumps(facts),
                    lambda name, ok: checks.append(ok),
                    "",
                    prior,
                )

        phase(
            "cc",
            ["get_issue", "get_issue", "create_version", "preview_action", "publish_version"],
            publish_fix,
        )
        phase(
            "cc",
            [
                "get_version",
                "start_task",
                "start_task",
                "record_version_evidence",
                "record_version_evidence",
            ],
        )
        for row in facts:
            row.update(
                status="closed",
                fixed="ver_fix",
                reason="completed",
                steps=["start", "resolve"],
                audit=True,
            )
        facts[1].update(overrides)
        phase("codex", ["get_task"] * 3 + ["advance_task"] * 2 + ["get_issue"] * 2)
        return len(checks) == 7 and all(checks)

    def test_both_issues(self):
        self.assertTrue(self.exercise())

    def test_one_success_cannot_cover_both_issues(self):
        with self.assertRaises(ScenarioError):
            self.exercise(issue="iss_a")
        for invalid in (
            dict(work="wk_other"),
            dict(old="ver_other"),
            dict(proof=False),
            dict(fixed="ver_other"),
            dict(audit=False),
            dict(task="task_other"),
            dict(status="open"),
            dict(steps=["start", "finish"]),
        ):
            with self.subTest(change=invalid):
                self.assertFalse(self.exercise(**invalid))


if __name__ == "__main__":
    unittest.main()
