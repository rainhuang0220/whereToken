#!/usr/bin/env python3
"""Three Pages checks through the workflow's own commands.

profile_pages.py --repair is the verify step. freshness_decide.sh is the
alert step. A fake origin and a fake gh stand in for Pages and GitHub.
"""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from threading import Thread
import unittest
from urllib.parse import urlsplit


ROOT = Path(__file__).resolve().parents[1]
PAGES = ROOT / "scripts" / "profile_pages.py"
DECIDE = ROOT / "scripts" / "freshness_decide.sh"
TITLE = "profile-freshness alert (pages)"


def bundle(revision, generated_at, total):
    day = generated_at[:10]
    identity = {"schema": "wheretoken.public-profile",
                "snapshot_id": "sha256:" + revision * 64,
                "as_of_date": day, "generated_at": generated_at}
    profile = {**identity, "schema_version": 2,
               "provenance": {"kind": "local_sanitized_snapshot", "refresh_mode": "manual_publish", "live_sync": False},
               "periods": {"all": {"totals": {"total": {"value": total}}}}}
    manifest = {**identity, "asset_revision": "sha256:" + revision * 64,
                "provenance": "local_sanitized_snapshot"}
    preview = (
        '<svg xmlns="http://www.w3.org/2000/svg">'
        f"<desc>Coding-agent token usage through {day}. No prompts, paths, or identifiers.</desc>"
        f'<metadata id="wheretoken-snapshot-id">{identity["snapshot_id"]}</metadata></svg>'
    ).encode()
    return {"manifest.json": json.dumps(manifest).encode(), "profile.json": json.dumps(profile).encode(),
            "preview-light.svg": preview, "preview-dark.svg": preview}


class Convergence(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.directory = Path(tmp.name)
        self.committed = self.directory / "committed"
        self.committed.mkdir()
        self.state = self.directory / "gh-state.json"
        self.state.write_text(json.dumps({
            "runs": [],
            "issues": [{"number": 64, "state": "closed", "title": TITLE, "classes": "pages_stale"}],
            "ops": [],
        }), encoding="utf-8")
        self.live = {}
        self.requests = []

        testcase = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                name = urlsplit(self.path).path.rsplit("/", 1)[-1]
                testcase.requests.append(name)
                response = testcase.live.get(name, 404)
                if isinstance(response, int):
                    self.send_response(response)
                    self.end_headers()
                    return
                self.send_response(200)
                self.end_headers()
                self.wfile.write(response)

            def log_message(self, *_):
                pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        thread = Thread(target=server.serve_forever, args=(0.05,), daemon=True)
        thread.start()
        self.addCleanup(thread.join, 2)
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        self.origin = f"http://127.0.0.1:{server.server_port}/whereToken/profile/"
        gh = self.directory / "gh"
        gh.write_text(r'''#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
state_path = Path(os.environ["GH_STATE"])

def load():
    return json.loads(state_path.read_text(encoding="utf-8"))

def save(state):
    state_path.write_text(json.dumps(state), encoding="utf-8")

args = sys.argv[1:]
state = load()
if args[:2] == ["run", "list"]:
    print(json.dumps(state["runs"]))
    sys.exit(0)
if args[:2] == ["workflow", "run"]:
    state["runs"].insert(0, {"status": "queued", "createdAt": os.environ["TEST_DISPATCH_AT"]})
    state["ops"].append("dispatch")
    save(state)
    sys.exit(0)
if args[:2] == ["issue", "list"]:
    want = "open"
    if "--state" in args:
        want = args[args.index("--state") + 1]
    print(json.dumps([{"number": item["number"], "title": item["title"]}
                      for item in state["issues"] if item["state"] == want]))
    sys.exit(0)
if args[:2] == ["issue", "view"]:
    number = int(args[2])
    body = ""
    for item in state["issues"]:
        if item["number"] == number:
            body = "classes: %s\n" % item["classes"]
    print(json.dumps({"body": body}))
    sys.exit(0)
if args[:2] == ["issue", "reopen"]:
    number = int(args[2])
    for item in state["issues"]:
        if item["number"] == number and item["state"] == "closed":
            item["state"] = "open"
            state["ops"].append("reopen %s" % number)
    save(state)
    sys.exit(0)
if args[:2] == ["issue", "edit"]:
    number = int(args[2])
    body = args[args.index("--body") + 1]
    classes = ""
    for line in body.splitlines():
        if line.startswith("classes:"):
            classes = line.split(":", 1)[1].strip()
    for item in state["issues"]:
        if item["number"] == number:
            item["classes"] = classes
            state["ops"].append("edit %s %s" % (number, classes))
    save(state)
    sys.exit(0)
if args[:2] == ["issue", "close"]:
    number = int(args[2])
    for item in state["issues"]:
        if item["number"] == number and item["state"] == "open":
            item["state"] = "closed"
            state["ops"].append("close %s" % number)
            if "--comment" in args:
                state["ops"].append("comment %s" % number)
    save(state)
    sys.exit(0)
if args[:2] == ["issue", "create"]:
    sys.stderr.write("did not expect a second pages issue\n")
    sys.exit(1)
sys.stderr.write("unexpected gh %s\n" % " ".join(args))
sys.exit(2)
''', encoding="utf-8")
        gh.chmod(0o755)
        self.env = dict(os.environ, PATH=f"{self.directory}{os.pathsep}{os.environ['PATH']}",
                        GITHUB_REPOSITORY="fixture/whereToken", GH_STATE=str(self.state))

    def write_commit(self, files):
        for name, payload in files.items():
            (self.committed / name).write_bytes(payload)

    def set_runs(self, runs):
        state = json.loads(self.state.read_text(encoding="utf-8"))
        state["runs"] = runs
        self.state.write_text(json.dumps(state), encoding="utf-8")

    def ops(self):
        return json.loads(self.state.read_text(encoding="utf-8"))["ops"]

    def issue(self):
        return json.loads(self.state.read_text(encoding="utf-8"))["issues"][0]

    def check(self, now, dispatch_at):
        env = dict(self.env, TEST_DISPATCH_AT=dispatch_at)
        run = subprocess.run([sys.executable, str(PAGES), "--dir", str(self.committed), "--url", self.origin,
                              "--repair", "--now", now], env=env, capture_output=True, text=True, timeout=10)
        self.assertEqual(run.returncode in (0, 1), True, run.stderr)
        alert = ""
        mirror = ""
        for line in run.stdout.splitlines():
            if line.startswith("pages_alert_class="):
                alert = line.split("=", 1)[1]
            if line.startswith("pages_mirror="):
                mirror = line.split("=", 1)[1]
        self.assertTrue(alert, run.stdout + run.stderr)
        decided = subprocess.run(["bash", str(DECIDE), "--actions-class", "ok", "--pages-alert", alert],
                                 env=env, capture_output=True, text=True, timeout=10)
        return mirror, alert, decided.returncode, run.stdout + decided.stdout

    def test_pending_converges_without_resetting_when_a_new_fallback_is_pushed(self):
        older = bundle("a", "2026-12-07T00:00:00Z", 100)
        pushed = bundle("b", "2026-12-07T01:00:00Z", 140)
        newer = bundle("c", "2026-12-07T02:00:00Z", 150)
        self.write_commit(pushed)
        self.live = dict(older)

        mirror, alert, code, _ = self.check("2026-12-07T01:01:00Z", "2026-12-07T01:00:30Z")
        self.assertEqual((mirror, alert, code), ("deploy_requested", "pending", 0))
        self.assertEqual(self.issue()["state"], "closed")
        self.assertEqual(self.ops(), ["dispatch"])

        self.set_runs([{"status": "completed", "createdAt": "2026-12-07T01:00:30Z"}])
        mirror, alert, code, _ = self.check("2026-12-07T01:40:00Z", "2026-12-07T01:40:00Z")
        self.assertEqual((mirror, alert, code), ("deploy_requested", "pending", 0))
        self.assertEqual(self.issue()["state"], "closed")
        self.assertNotIn("reopen 64", self.ops())

        self.live = dict(pushed)
        mirror, alert, code, out = self.check("2026-12-07T01:50:00Z", "2026-12-07T01:50:00Z")
        self.assertEqual((mirror, alert, code), ("verified", "ok", 0))
        self.assertIn("freshness_outcome=ok", out)
        self.assertEqual(self.issue()["state"], "closed")
        self.assertNotIn("comment 64", self.ops())

        self.live = dict(older)
        self.set_runs([
            {"status": "queued", "createdAt": "2026-12-07T02:00:30Z"},
            {"status": "completed", "createdAt": "2026-12-07T01:00:30Z"},
        ])
        self.write_commit(newer)
        mirror, alert, code, out = self.check("2026-12-07T02:31:00Z", "2026-12-07T02:31:00Z")
        self.assertEqual((mirror, alert, code), ("stale", "pages_stale", 0))
        self.assertIn("deploy_wait_exceeded", out)
        self.assertIn("reopen 64", self.ops())
        self.assertEqual(self.issue()["state"], "open")
        self.assertNotIn("comment 64", self.ops())
        edits = [op for op in self.ops() if op.startswith("edit 64")]
        self.assertEqual(len(edits), 1)

        mirror, alert, code, _ = self.check("2026-12-07T03:40:00Z", "2026-12-07T03:40:00Z")
        self.assertEqual((mirror, alert, code), ("stale", "pages_stale", 0))
        self.assertEqual([op for op in self.ops() if op.startswith("edit 64")], edits)
        self.assertNotIn("comment 64", self.ops())

        self.live = {"manifest.json": 503}
        mirror, alert, code, _ = self.check("2026-12-07T03:50:00Z", "2026-12-07T03:50:00Z")
        self.assertEqual((mirror, alert, code), ("unavailable", "unreadable", 0))
        self.assertEqual(self.issue()["state"], "open")
        self.assertNotIn("close 64", self.ops())
        self.assertNotIn("comment 64", self.ops())


if __name__ == "__main__":
    unittest.main()
