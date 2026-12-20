"""Synthetic payloads and mocked signing services only."""
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import macos
import packages as pkg
import publish


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(tmp.name)
        env = patch.dict(os.environ, {
            "GITHUB_EVENT_NAME": "push", "GITHUB_REF_TYPE": "tag", "GITHUB_REF_NAME": "v0.7.1",
            "GITHUB_SHA": "0" * 40, "GITHUB_REPOSITORY": "sample/repo",
        }, clear=True)
        env.start()
        self.addCleanup(env.stop)

    def windows(self):
        Path("packages").mkdir()
        for index, name in enumerate(pkg.names("windows")):
            payload = b"MZ" + bytes(58) + b"\x40\0\0\0PE\0\0" + (b"\x64\x86", b"\x64\xaa")[index]
            files = {doc: doc.encode() for doc in pkg.DOCS}
            files["wheretoken.exe"] = payload
            pkg.write_archive(Path("packages", name), "windows", files)

    def test_verify_reads_repacked_executable(self):
        self.windows()
        pkg.native("windows", False)
        p = Path("payload/arm64/wheretoken.exe")
        p.write_bytes(p.read_bytes() + b"changed")
        pkg.native("windows", True)
        self.assertEqual(p.read_bytes(), Path("verified/arm64/wheretoken.exe").read_bytes())
        self.assertNotEqual(pkg.seal(Path("signed")), pkg.seal(Path("packages")))

    def test_bad_entry_or_arch_rejected(self):
        self.windows()
        p = Path("packages", pkg.names("windows")[0])
        with self.assertRaisesRegex(ValueError, "Wrong binary"):
            pkg.read_archive(p, "windows", "arm64")
        with zipfile.ZipFile(p, "a") as z:
            z.writestr("../untrusted", b"x")
        with self.assertRaisesRegex(ValueError, "Invalid archive"):
            pkg.native("windows", False)
        self.assertFalse(Path("untrusted").exists())

    def fixture(self):
        for platform in ("linux", "darwin", "windows"):
            folder = Path("packages" if platform == "linux" else platform)
            folder.mkdir()
            for name in pkg.names(platform):
                (folder / name).write_bytes(name.encode())
            os.environ[platform.upper() + "_SHA"] = pkg.seal(folder)

    def test_artifact_tampering_stops_collection(self):
        self.fixture()
        Path("darwin", pkg.names("darwin")[0]).write_bytes(b"replaced")
        with self.assertRaisesRegex(ValueError, "digest mismatch"):
            pkg.collect()

    @patch("macos.run")
    def test_missing_credentials_never_open_keychain(self, run):
        with self.assertRaisesRegex(ValueError, "Missing Apple"):
            macos.sign("TESTTEAM00", Path.cwd())
        run.assert_not_called()

    @patch("macos.time.sleep")
    @patch("macos.subprocess.run")
    @patch("macos.run")
    def test_verify_requires_timestamp_and_online_ticket(self, run, tool, sleep):
        run.return_value = "flags=0x10000(runtime)"
        with self.assertRaisesRegex(ValueError, "Missing secure timestamp"):
            macos.verify("verified", "TESTTEAM00", True)
        tool.assert_not_called()
        run.return_value += "\nTimestamp=example"
        tool.return_value.returncode = 1
        with self.assertRaisesRegex(ValueError, "No notarization ticket"):
            macos.verify("verified", "TESTTEAM00", True)
        self.assertIn("--check-notarization", tool.call_args.args[0])

    @patch("macos.run")
    def test_rejected_notarization_stops_release(self, run):
        def fake(*args):
            if "find-identity" in args:
                return "A" * 40 + ' "Developer ID Application: Example (TESTTEAM00)"'
            if "--display" in args:
                return "flags=0x10000(runtime)\nTimestamp=example"
            if "notarytool" in args:
                return json.dumps({"status": "Invalid", "id": "0" * 32})
            return ""

        run.side_effect = fake
        for name in ("SIGN_P12", "SIGN_PASSWORD", "NOTARY_KEY", "NOTARY_KEY_ID", "NOTARY_ISSUER_ID"):
            os.environ["MACOS_" + name] = "dGVzdA=="
        for arch in pkg.ARCHES:
            Path("payload", arch).mkdir(parents=True)
            Path("payload", arch, "wheretoken").write_bytes(b"test")
        with self.assertRaisesRegex(ValueError, "not accepted"):
            macos.sign("TESTTEAM00", Path.cwd())
        self.assertTrue(any("delete-keychain" in call.args for call in run.call_args_list))

    @patch("publish.api")
    def test_no_publication_on_dispatch_tag_move_or_existing_release(self, api):
        os.environ["GITHUB_EVENT_NAME"] = "workflow_dispatch"
        with self.assertRaises(ValueError):
            publish.publish()
        api.assert_not_called()
        os.environ["GITHUB_EVENT_NAME"] = "push"
        ref = {"object": {"type": "commit", "sha": "0" * 40}}
        api.side_effect = [{"object": {"type": "commit", "sha": "1" * 40}},
                           ref, [[{"tag_name": "v0.7.1"}]]]
        with self.assertRaisesRegex(ValueError, "moved"):
            publish.publish()
        with self.assertRaisesRegex(ValueError, "already exists"):
            publish.publish()
        self.assertFalse(any("POST" in call.args for call in api.call_args_list))

    @patch("publish.api")
    def test_only_correct_new_draft_can_go_public(self, api):
        self.fixture()
        pkg.collect()
        assets = [{"name": f.name, "state": "uploaded", "digest": "sha256:" + pkg.digest(f.read_bytes())}
                  for f in Path("final").iterdir()]
        draft = {"id": 12, "draft": True, "tag_name": "v0.7.1", "assets": assets}
        ref = {"object": {"type": "commit", "sha": "0" * 40}}
        responses = [ref, [[]], draft] + [{}] * 11 + [draft, ref, {}]
        api.side_effect = responses
        publish.publish()
        api.assert_called_with("repos/sample/repo/releases/12", "-X", "PATCH", "-F", "draft=false")
        api.reset_mock()
        assets[0]["digest"] = "sha256:invalid"
        api.side_effect = responses
        with self.assertRaisesRegex(ValueError, "mismatch"):
            publish.publish()
        self.assertFalse(any("PATCH" in call.args for call in api.call_args_list))
