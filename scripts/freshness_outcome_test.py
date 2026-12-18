#!/usr/bin/env python3
"""Exit status for a recorded alert, a new class, and a broken check."""

import importlib.util
from pathlib import Path
import unittest

SPEC = importlib.util.spec_from_file_location(
    "freshness_outcome", Path(__file__).with_name("freshness_outcome.py"))
outcome = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(outcome)


class OutcomeTest(unittest.TestCase):
    def test_first_alert_is_recorded_without_failing_the_job(self):
        code, name, classes = outcome.decide("collection_stale", "opened", "pending", "skipped")
        self.assertEqual((code, name), (0, "degraded"))
        self.assertEqual(classes, ["collection_stale"])

    def test_the_same_alert_again_stays_successful(self):
        code, name, _ = outcome.decide("collection_stale", "already-open", "pending", "skipped")
        self.assertEqual((code, name), (0, "degraded"))

    def test_a_new_pages_class_is_still_not_a_job_failure(self):
        code, name, classes = outcome.decide(
            "collection_stale", "already-open", "pages_stale", "opened")
        self.assertEqual((code, name), (0, "degraded"))
        self.assertEqual(classes, ["collection_stale", "pages_stale"])

    def test_partial_recovery_keeps_the_remaining_class(self):
        code, name, classes = outcome.decide("collection_stale", "already-open", "ok", "ok")
        self.assertEqual((code, name), (0, "degraded"))
        self.assertEqual(classes, ["collection_stale"])

    def test_full_recovery_is_ok(self):
        code, name, classes = outcome.decide("ok", "ok", "ok", "ok")
        self.assertEqual((code, name, classes), (0, "ok", []))

    def test_an_unread_pages_mirror_does_not_count_as_recovery_or_failure(self):
        code, name, _ = outcome.decide("ok", "ok", "unreadable", "skipped")
        self.assertEqual((code, name), (0, "unreadable"))

    def test_a_failed_alert_write_fails_the_job(self):
        code, name, _ = outcome.decide("collection_stale", "lookup-failed", "pending", "skipped")
        self.assertEqual((code, name), (1, "execution_failed"))

    def test_a_pages_check_crash_fails_the_job(self):
        code, name, _ = outcome.decide("ok", "ok", "execution_failed", "skipped")
        self.assertEqual((code, name), (1, "execution_failed"))

    def test_summary_names_the_degraded_classes_and_the_pages_observation(self):
        text = outcome.summary("degraded", "collection_stale", "pending", ["collection_stale"])
        self.assertIn("degraded", text)
        self.assertIn("collection_stale", text)
        self.assertIn("pages=pending", text)
        self.assertNotIn("pages_stale", text)


if __name__ == "__main__":
    unittest.main()
