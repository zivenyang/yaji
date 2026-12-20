"""Offline checks of the handoff verdict. No OAuth, database or model calls."""

import json
import unittest
from unittest.mock import patch
from urllib.error import HTTPError

from natural import handoff_phase


class HandoffTest(unittest.TestCase):
    def run_scenario(self, *, missing_preview=False, anonymous_status=404, **overrides):
        prior, facts, ops, checks = {}, {}, [], {}
        original = ["wk_original", "ver_original", "original_digest", "task_original"]

        def run(client, calls):
            def ask(prompt):
                for value in original:
                    self.assertNotIn(value, prompt)
                ops.extend(calls)

            handoff_phase(
                client,
                ask,
                lambda: ops,
                lambda _: json.dumps(facts),
                checks.__setitem__,
                "http://127.0.0.1:1",
                prior,
            )

        facts.update(
            target=original, versionStatus="ready", private=True, clients=1, steps=["start"]
        )
        run("cc", ["create_work", "create_version", "start_task"])
        facts.update(versionStatus="published", clients=2, steps=["start", "publish"], audited=True)
        facts.update(overrides)
        calls = ["get_task", "get_task", "advance_task"]
        if not missing_preview:
            calls.insert(2, "preview_action")
        with patch(
            "natural.urllib.request.urlopen",
            side_effect=HTTPError("http://127.0.0.1:1", anonymous_status, "", {}, None),
        ):
            run("codex", calls)
        return checks

    def test_verified_handoff(self):
        checks = self.run_scenario()
        self.assertEqual(len(checks), 6)
        self.assertTrue(all(checks.values()))

    def test_rejects_unverified_handoff(self):
        for change in [
            {"missing_preview": True},
            {"target": ["wk_other", "v", "d", "t"]},
            {"clients": 1},
            {"audited": False},
            {"steps": ["start", "publish", "finish"]},
            {"private": False},
            {"anonymous_status": 503},
            {"versionStatus": "ready"},
        ]:
            with self.subTest(change=change):
                self.assertFalse(all(self.run_scenario(**change).values()))


if __name__ == "__main__":
    unittest.main()
