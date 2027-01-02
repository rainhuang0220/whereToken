"""Upload only to a newly allocated draft. Never resume or overwrite an existing release."""
import json
import os
from pathlib import Path
import subprocess

from packages import digest, manifest, names, require, version


def api(path, *options):
    return json.loads(subprocess.check_output(["gh", "api", path, *options]))


def check_tag(repo, tag, sha):
    ref = api(f"{repo}/git/ref/tags/{tag}")["object"]
    if ref["type"] == "tag":
        ref = api(f"{repo}/git/tags/{ref['sha']}")["object"]
    require(ref["type"] == "commit" and ref["sha"] == sha, "Release tag moved")


def publish():
    require(os.environ["GITHUB_EVENT_NAME"] == "push" and os.environ["GITHUB_REF_TYPE"] == "tag",
            "Only a release tag can publish")
    tag, sha = "v" + version(), os.environ["GITHUB_SHA"]
    repo = "repos/" + os.environ["GITHUB_REPOSITORY"]
    check_tag(repo, tag, sha)
    releases = repo + "/releases"
    pages = api(releases + "?per_page=100", "--paginate", "--slurp")
    require(not any(r["tag_name"] == tag for page in pages for r in page), "Release or draft already exists")
    final = Path("final")
    files = sorted(final.iterdir())
    assets = names("linux") + names("darwin") + names("windows")
    require({f.name for f in files} == {*assets, "checksums.txt"}, "Unexpected release assets")
    require((final / "checksums.txt").read_bytes() == manifest(final, assets), "Final checksums mismatch")
    expected = {f.name: "sha256:" + digest(f.read_bytes()) for f in files}
    draft = api(releases, "-X", "POST", "-f", f"tag_name={tag}", "-f", f"name={tag}",
                "-f", f"target_commitish={sha}", "-F", "draft=true", "-F", "generate_release_notes=true")
    require(draft["draft"] and draft["tag_name"] == tag, "Expected new draft")
    path = f"{releases}/{int(draft['id'])}"
    for f in files:
        api(f"https://uploads.github.com/{path}/assets?name={f.name}", "-X", "POST",
            "-H", "Content-Type: application/octet-stream", "--input", str(f))
    result = api(path)
    require(result["draft"] and result["tag_name"] == tag and len(result["assets"]) == len(expected),
            "Draft changed during upload")
    require({a["name"]: a["digest"] for a in result["assets"] if a["state"] == "uploaded"} == expected,
            "GitHub asset checksums mismatch")
    check_tag(repo, tag, sha)
    api(path, "-X", "PATCH", "-F", "draft=false")


if __name__ == "__main__":
    publish()
