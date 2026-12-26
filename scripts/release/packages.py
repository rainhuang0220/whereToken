"""Operate on known GoReleaser members only. Never execute or extract arbitrary inputs."""
import hashlib
import io
import os
from pathlib import Path
import re
import shutil
import stat
import struct
import sys
import tarfile
import zipfile

ARCHES = ("amd64", "arm64")
DOCS = (
    "CHANGELOG.md", "LICENSE", "README.md", "docs/cli-json.schema.json",
    "docs/hosted-reconciliation.md", "docs/wheretoken.1", "completions/_wheretoken",
    "completions/wheretoken.bash", "completions/wheretoken.fish", "completions/wheretoken.ps1",
)


def require(condition, message):
    if not condition:
        raise ValueError(message)


def version():
    if os.environ["GITHUB_EVENT_NAME"] != "push":
        return "0.0.0"
    tag = os.environ["GITHUB_REF_NAME"]
    require(re.fullmatch(r"v0\.7\.(0|[1-9][0-9]*)", tag), "Expected a stable v0.7.x tag")
    return tag[1:]


def names(platform):
    ext = "zip" if platform == "windows" else "tar.gz"
    archives = [f"wheretoken_{platform}_{a}.{ext}" for a in ARCHES]
    if platform == "linux":
        archives.extend(f"wheretoken_{version()}_linux_{a}.{e}" for a in ARCHES for e in ("deb", "rpm"))
    return archives


def digest(data):
    return hashlib.sha256(data).hexdigest()


def manifest(folder, files):
    return "".join(f"{digest((folder / f).read_bytes())}  {f}\n" for f in sorted(files)).encode()


def binary(platform):
    return "wheretoken.exe" if platform == "windows" else "wheretoken"


def check_image(data, platform, arch):
    index = ARCHES.index(arch)
    if platform == "windows":
        offset = struct.unpack_from("<I", data, 60)[0]
        valid = data[:2] == b"MZ" and data[offset:offset+6] == (b"PE\0\0" + (b"\x64\x86", b"\x64\xaa")[index])
    elif platform == "darwin":
        valid = data[:8] == b"\xcf\xfa\xed\xfe" + (b"\x07", b"\x0c")[index] + b"\0\0\x01"
    else:
        valid = data[:6] == b"\x7fELF\x02\x01" and data[18:20] == (b"\x3e\0", b"\xb7\0")[index]
    require(valid, f"Wrong binary for {platform}/{arch}")


def read_archive(path, platform, arch):
    exe = binary(platform)
    expected = set(DOCS) | {exe}
    files = {}
    with (zipfile.ZipFile(path) if platform == "windows" else tarfile.open(path, "r:gz")) as archive:
        for item in (archive.infolist() if platform == "windows" else archive):
            if platform == "windows":
                name, size = item.orig_filename, item.file_size
                require(stat.S_IFMT(item.external_attr >> 16) in (0, stat.S_IFREG), "Not a file")
            else:
                name, size = item.name, item.size
                require(item.isfile() and (name != exe or item.mode & 0o111), "Bad member type or mode")
            require(name in expected and name not in files and 0 < size <= 128 << 20, "Invalid archive entry")
            contents = archive.read(item) if platform == "windows" else archive.extractfile(item).read()
            files[name] = contents
    require(files.keys() == expected, "Incomplete archive")
    check_image(files[exe], platform, arch)
    return files


def write_archive(path, platform, files):
    exe = binary(platform)
    with (zipfile.ZipFile(path, "x", zipfile.ZIP_DEFLATED) if platform == "windows"
          else tarfile.open(path, "x:gz")) as archive:
        for name in (*DOCS, exe):
            data = files[name]
            if platform == "windows":
                archive.writestr(name, data)
            else:
                info = tarfile.TarInfo(name)
                info.size, info.mode = len(data), 0o755 if name == exe else 0o644
                archive.addfile(info, io.BytesIO(data))


def stage():
    dist = Path("dist")
    assets = names("linux") + names("darwin") + names("windows")
    require(manifest(dist, assets) == (dist / "checksums.txt").read_bytes(), "Build checksums mismatch")
    for platform in ("linux", "darwin", "windows"):
        for arch, name in zip(ARCHES, names(platform)):
            files = read_archive(dist / name, platform, arch)
            for doc in DOCS:
                require(files[doc] == Path(doc).read_bytes(), f"Unexpected contents of {doc}")
    Path("packages").mkdir()
    for name in assets:
        shutil.copyfile(dist / name, Path("packages", name))


def native(platform, repack):
    require(platform in ("darwin", "windows"), "Unexpected target")
    directory = Path("verified" if repack else "payload")
    directory.mkdir()
    if repack:
        Path("signed").mkdir()
    for arch, name in zip(ARCHES, names(platform)):
        dest = Path(arch, binary(platform))
        archive = Path("packages", name)
        files = read_archive(archive, platform, arch)
        if repack:
            files[dest.name] = (Path("payload") / dest).read_bytes()
            archive = Path("signed", name)
            write_archive(archive, platform, files)
            extracted = read_archive(archive, platform, arch)
            require(extracted == files, "Repack changed contents")
            files = extracted
        (directory / arch).mkdir()
        (directory / dest).write_bytes(files[dest.name])
        (directory / dest).chmod(0o755)


def seal(directory):
    files = [p.name for p in directory.iterdir()]
    return digest(manifest(directory, files))


def collect():
    final = Path("final")
    final.mkdir()
    assets = []
    for platform in ("linux", "darwin", "windows"):
        directory = Path("packages" if platform == "linux" else platform)
        require(seal(directory) == os.environ[platform.upper() + "_SHA"], "Artifact digest mismatch")
        for name in names(platform):
            shutil.copyfile(directory / name, final / name)
            assets.append(name)
    (final / "checksums.txt").write_bytes(manifest(final, assets))


if __name__ == "__main__":
    command, *args = sys.argv[1:]
    if command == "stage":
        stage()
    elif command in ("unpack", "repack"):
        require(seal(Path("packages")) == os.environ["PACKAGES_SHA"], "Build digest mismatch")
        native(args[0], command == "repack")
    elif command == "seal":
        print("sha=" + seal(Path(args[0])))
    elif command == "collect":
        collect()
    else:
        sys.exit("Unknown packaging command")
