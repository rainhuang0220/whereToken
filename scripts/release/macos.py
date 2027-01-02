"""Developer ID signing on a disposable GitHub-hosted macOS runner."""
import base64
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import tempfile
import time
import uuid
import zipfile

from packages import ARCHES, require


def run(*args):
    # Never propagate a secret-bearing argv (security import, unlock, etc.) into CI logs.
    stderr = subprocess.PIPE if args[0] == "xcrun" else subprocess.STDOUT
    result = subprocess.run(args, stdout=subprocess.PIPE, stderr=stderr, text=True)
    require(result.returncode == 0, f"{args[0]} failed")
    return result.stdout


def verify(folder, team, online):
    requirement = ('anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] exists '
                   f'and certificate leaf[subject.OU] = "{team}" and identifier "io.github.rainhuang0220.wheretoken"')
    for arch in ARCHES:
        path = Path(folder, arch, "wheretoken")
        run("codesign", "--verify", "--strict", "-R", requirement, path)
        info = run("codesign", "--display", "--verbose=4", path)
        require(re.search(r"^Timestamp=.+", info, re.M) and "(runtime)" in info,
                "Missing secure timestamp or hardened runtime")
        if online:
            # Apple's ticket may take a short time to propagate after Accepted.
            for attempt in range(6):
                if subprocess.run(["codesign", "--verify", "--check-notarization", path]).returncode == 0:
                    break
                require(attempt < 5, "No notarization ticket")
                time.sleep(15)


def sign(team, tmp):
    cert, password, key, key_id, issuer = (os.environ.pop("MACOS_" + name, "") for name in (
        "SIGN_P12", "SIGN_PASSWORD", "NOTARY_KEY", "NOTARY_KEY_ID", "NOTARY_ISSUER_ID"))
    require(all((cert, password, key, key_id, issuer)), "Missing Apple signing credentials")
    p12, p8, chain = tmp / "sign.p12", tmp / "key.p8", tmp / "temp.keychain-db"
    chain_password = secrets.token_hex(32)
    run("security", "create-keychain", "-p", chain_password, chain)
    try:
        run("security", "unlock-keychain", "-p", chain_password, chain)
        p12.write_bytes(base64.b64decode(cert))
        run("security", "import", p12, "-P", password, "-k", chain, "-T", "/usr/bin/codesign")
        p12.unlink()
        run("security", "set-key-partition-list", "-S", "apple-tool:,apple:,codesign:", "-s", "-k", chain_password, chain)
        identities = run("security", "find-identity", "-v", "-p", "codesigning", chain)
        matches = re.findall(r'([0-9a-fA-F]{40}) "Developer ID Application: .+ \(' + team + r'\)"', identities)
        require(len(matches) == 1, "Expected one valid Developer ID Application identity for the team")
        for arch in ARCHES:
            run("codesign", "--force", "--options", "runtime", "--timestamp", "--keychain", chain,
                "--sign", matches[0], "--identifier", "io.github.rainhuang0220.wheretoken",
                Path("payload", arch, "wheretoken"))
    finally:
        run("security", "delete-keychain", chain)

    verify("payload", team, False)
    upload = tmp / "notarize.zip"
    with zipfile.ZipFile(upload, "x", zipfile.ZIP_DEFLATED) as z:
        for arch in ARCHES:
            z.write(Path("payload", arch, "wheretoken"), f"{arch}/wheretoken")
    p8.write_bytes(base64.b64decode(key))
    response = run("xcrun", "notarytool", "submit", upload, "--key", p8, "--key-id", key_id,
                   "--issuer", issuer, "--wait", "--timeout", "30m", "--output-format", "json")
    submission = json.loads(response)
    print("Apple notary submission", uuid.UUID(submission["id"]))
    require(submission["status"] == "Accepted", "Notarization not accepted")


if __name__ == "__main__":
    team = os.environ.get("MACOS_TEAM_ID", "")
    require(re.fullmatch("[A-Z0-9]{10}", team), "Missing or invalid MACOS_TEAM_ID")
    if sys.argv[1:] == ["verify"]:
        verify("verified", team, True)
    elif sys.argv[1:] == ["sign"]:
        require(os.environ.get("SIGN_RUNNER") == "github-hosted" and
                os.environ.get("GITHUB_EVENT_NAME") == "push", "Only sign in a hosted tag job")
        os.umask(0o077)
        with tempfile.TemporaryDirectory(dir=os.environ["RUNNER_TEMP"]) as tmp:
            sign(team, Path(tmp))
    else:
        sys.exit("Expected sign or verify")
