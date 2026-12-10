#!/usr/bin/env python3
"""Decide whether one freshness run should fail the job.

A recorded business alert keeps its issue open and exits 0. The step
summary still says the run is degraded. Repeating that state must not
fail the job, because a failure conclusion is what sends another mail
and what the local watcher would call workflow_failed.

The job still fails when the checker crashes, the Pages check cannot
classify a result, or the alert cannot be written.
"""

import argparse
import sys

# Pages results that are not a confirmed mirror failure and not a recovery.
# pending: a deploy was requested or is already running.
# unreadable: the fetch failed, so this run cannot close or reopen.
OBSERVE_PAGES = {"pending", "unreadable"}
RECORDED_NOTIFY = {"opened", "reopened", "updated", "already-open", "ok"}


def decide(actions_class, actions_notify, pages_alert, pages_notify):
    """Return (exit_code, outcome, business_classes)."""
    execution = []
    if actions_class and actions_notify not in RECORDED_NOTIFY:
        execution.append("alert_write_failed")
    if pages_alert in ("ok", "pages_stale") and pages_notify not in RECORDED_NOTIFY:
        execution.append("alert_write_failed")
    if not actions_class:
        execution.append("actions_check_failed")
    if pages_alert in ("", "execution_failed"):
        execution.append("pages_check_failed")
    business = []
    if actions_class and actions_class != "ok":
        business.extend(actions_class.split())
    if pages_alert == "pages_stale":
        business.append("pages_stale")
    if execution:
        return 1, "execution_failed", business
    if business:
        return 0, "degraded", business
    if pages_alert in OBSERVE_PAGES:
        return 0, pages_alert, []
    return 0, "ok", []


def summary(outcome, actions_class, pages_alert, business):
    pages = pages_alert or "unknown"
    actions = actions_class or "unknown"
    if outcome == "execution_failed":
        return f"profile freshness execution_failed class={actions} pages={pages}"
    if outcome == "degraded":
        shown = " ".join(business) if business else actions
        return f"profile freshness degraded class={shown} pages={pages}"
    if outcome in OBSERVE_PAGES:
        return f"profile freshness {outcome} class={actions} pages={pages}"
    return "profile freshness class=ok pages=ok"


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--actions-class", default="")
    parser.add_argument("--actions-notify", default="skipped")
    parser.add_argument("--pages-alert", default="")
    parser.add_argument("--pages-notify", default="skipped")
    args = parser.parse_args(argv)
    code, outcome, business = decide(
        args.actions_class.strip(),
        args.actions_notify.strip(),
        args.pages_alert.strip(),
        args.pages_notify.strip(),
    )
    print(f"freshness_outcome={outcome}")
    print(summary(outcome, args.actions_class.strip(), args.pages_alert.strip(), business))
    return code


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
