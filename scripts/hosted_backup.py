#!/usr/bin/env python3
"""Stream an InnoDB database to age. See docs/hosted-backup.md for setup."""
import argparse
from datetime import datetime, timezone
import fcntl
import hashlib
import os
from pathlib import Path
import re
import secrets
import shlex
import stat
import subprocess as sp
import sys
import tempfile

DUMP = "dump.sql.age"
SUM = "SHA256SUMS"
AGE_HEADER = b"age-encryption.org/v1\n"
QUIET = {"stderr": sp.DEVNULL}


class BackupError(Exception):
    pass


def require(valid, message):
    if not valid:
        raise BackupError(message)


def private_file(path):
    info = path.lstat()
    require(path.is_absolute() and stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid()
            and not info.st_mode & 0o077, "expected an absolute, owner-only regular file")


def dump_command(args):
    require(re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_$-]{0,63}", args.database), "invalid database")
    require(args.defaults_file.is_absolute(), "use an absolute client option file path")
    dump = [args.mysqldump, f"--defaults-file={args.defaults_file}",
            "--single-transaction", "--quick", "--skip-lock-tables", "--no-tablespaces",
            "--hex-blob", "--default-character-set=utf8mb4", "--set-gtid-purged=OFF",
            "--skip-add-drop-table", "--skip-add-locks", "--skip-triggers",
            "--comments", "--dump-date", args.database]
    if not args.ssh:
        require(not args.identity_file and not args.ssh_port, "SSH options require --ssh")
        private_file(args.defaults_file)
        return dump
    require(re.fullmatch(r"(?:[\w.][\w.-]*@)?[\w.:][\w.:-]*", args.ssh, re.ASCII), "invalid SSH alias")
    ssh = ["ssh", "-nT"]
    for option in ("BatchMode=yes", "ForwardAgent=no", "ForwardX11=no", "ClearAllForwardings=yes",
                   "StrictHostKeyChecking=yes", "UpdateHostKeys=no", "ControlPath=none",
                   "IgnoreUnknown=UseKeychain", "UseKeychain=no", "AddKeysToAgent=no",
                   "PermitLocalCommand=no", "ConnectTimeout=15", "ServerAliveInterval=30"):
        ssh.extend(["-o", option])
    if args.identity_file:
        private_file(args.identity_file)
        ssh.extend(["-o", "IdentitiesOnly=yes", "-i", str(args.identity_file)])
    if args.ssh_port is not None:
        require(1 <= args.ssh_port <= 65535, "invalid SSH port")
        ssh.extend(["-p", str(args.ssh_port)])
    remote = ["env", "-u", "MYSQL_PWD", "MYSQL_TEST_LOGIN_FILE=/dev/null/none", *dump]
    return [*ssh, args.ssh, shlex.join(remote)]


def check_stream(source, sink=None):
    # Bounded memory even for a multi-megabyte INSERT. Check mysqldump framing
    # and reject empty or partial dumps before publishing or opening the target.
    tail = b""
    tables = False
    while chunk := source.read(256 * 1024):
        if not tail:
            require(chunk.startswith(b"-- MySQL dump "), "expected Oracle MySQL dump")
        block = tail + chunk
        require(not re.search(rb"(?im)^SET\s+@@GLOBAL\.GTID_PURGED", block), "GTID state in dump")
        tables |= b"\nCREATE TABLE " in block
        tail = block[-256:]
        if sink is not None:
            sink.write(chunk)
    require(tables and re.search(rb"\n-- Dump completed on [0-9: -]+\s*$", tail),
            "missing tables or incomplete dump")


def checksum(stream):
    require(stream.read(len(AGE_HEADER)) == AGE_HEADER, "invalid age ciphertext")
    stream.seek(0)
    result = hashlib.sha256()
    for block in iter(lambda: stream.read(1024 * 1024), b""):
        result.update(block)
    stream.seek(0)
    return f"{result.hexdigest()}  {DUMP}\n".encode()


def verify(directory, ciphertext):
    require((directory / SUM).stat().st_size < 128 and
            (directory / SUM).read_bytes() == checksum(ciphertext), "SHA-256 mismatch")


def retain(output, prefix, current, keep):
    # Each source has its own namespace. Never recurse into unrelated directories.
    previous = sorted((entry for entry in output.iterdir() if entry != current and
                       re.fullmatch(prefix + r"\d{8}T\d{12}Z-[a-f0-9]{12}", entry.name)
                       and not entry.is_symlink() and entry.is_dir()), reverse=True)
    for entry in previous[keep - 1:]:
        if {p.name for p in entry.iterdir()} != {SUM, DUMP}:
            continue
        if not all(not p.is_symlink() and p.is_file() for p in entry.iterdir()):
            continue
        with (entry / DUMP).open("rb") as file:
            verify(entry, file)
        (entry / DUMP).unlink()
        (entry / SUM).unlink()
        entry.rmdir()


def backup(args):
    require(args.keep is None or args.keep > 0, "--keep must be positive")
    require(re.fullmatch(r"age1[a-z0-9]{40,}", args.recipient), "expected an age public recipient")
    command = dump_command(args)
    output = args.output
    output.mkdir(mode=0o700, parents=True, exist_ok=True)
    info = output.lstat()
    require(stat.S_ISDIR(info.st_mode) and not info.st_mode & 0o077 and info.st_uid == os.getuid(),
            "use a private output directory (mode 0700)")
    lock = os.open(output, os.O_RDONLY | os.O_DIRECTORY)
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        source = [args.database, str(args.defaults_file), args.ssh or "", str(args.ssh_port), args.recipient]
        prefix = "hosted-" + hashlib.sha256("\0".join(source).encode()).hexdigest()[:16] + "-"
        now = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")
        current = output / (prefix + now + "-" + secrets.token_hex(6))
        with tempfile.TemporaryDirectory(prefix=".partial-", dir=output) as tmp:
            stage = Path(tmp)
            with (stage / DUMP).open("x+b") as file:
                with sp.Popen(command, stdin=sp.DEVNULL, stdout=sp.PIPE, **QUIET) as dump, \
                     sp.Popen(["age", "-e", "-r", args.recipient], stdin=sp.PIPE, stdout=file, **QUIET) as age:
                    check_stream(dump.stdout, age.stdin)
                require(dump.returncode == 0, "mysqldump or SSH failed")
                require(age.returncode == 0 and file.tell() > 0, "age encryption failed")
                os.fsync(file.fileno())
                file.seek(0)
                with (stage / SUM).open("xb") as sums:
                    sums.write(checksum(file))
                    sums.flush()
                    os.fsync(sums.fileno())
            stage.rename(current)
        print(current, flush=True)
        if args.keep:
            retain(output, prefix, current, args.keep)
    finally:
        os.close(lock)


def restore(args, file):
    require(re.fullmatch(r"restore_[A-Za-z0-9_]{1,56}", args.database),
            "a pre-created restore_ database is required")
    require(args.socket.is_absolute() and args.socket.is_socket(), "a local Unix socket is required")
    private_file(args.identity)
    private_file(args.defaults_file)
    decrypt = ["age", "-d", "-i", str(args.identity)]
    with sp.Popen(decrypt, stdin=file, stdout=sp.PIPE, **QUIET) as age:
        check_stream(age.stdout)
    require(age.returncode == 0, "age authentication failed")
    file.seek(0)
    mysql = [args.mysql, f"--defaults-file={args.defaults_file}", "--protocol=SOCKET",
             "--host=localhost", f"--socket={args.socket}", f"--database={args.database}",
             "--batch", "--skip-column-names", "--binary-mode", "--local-infile=0",
             "--skip-reconnect", "--skip-force", "--default-character-set=utf8mb4"]
    query = ("SELECT @@GLOBAL.skip_networking, DATABASE(), "
             "(SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()), "
             "(SELECT COUNT(*) FROM information_schema.routines WHERE routine_schema=DATABASE()), "
             "(SELECT COUNT(*) FROM information_schema.events WHERE event_schema=DATABASE())")
    check = sp.run([*mysql, "-e", query], stdin=sp.DEVNULL, stdout=sp.PIPE, **QUIET)
    expected = f"1\t{args.database}\t0\t0\t0".encode()
    require(check.returncode == 0 and check.stdout.strip() == expected,
            "target must be an empty isolated database on a --skip-networking server")
    with sp.Popen(decrypt, stdin=file, stdout=sp.PIPE, **QUIET) as age:
        result = sp.run(mysql, stdin=age.stdout, stdout=sp.DEVNULL, **QUIET)
    require(age.returncode == 0 and result.returncode == 0,
            "restore failed; discard the partial sandbox and retry with an empty database")
    print("Restored to the isolated database. Check tables and row counts before use.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    create = commands.add_parser("backup", help="encrypt a local or remote MySQL dump")
    create.add_argument("--output", type=Path, required=True)
    create.add_argument("--recipient", required=True, help="age1… public recipient")
    create.add_argument("--ssh", help="[user@]host or configured OpenSSH alias")
    create.add_argument("--identity-file", type=Path, help="existing SSH identity file")
    create.add_argument("--ssh-port", type=int)
    create.add_argument("--mysqldump", default="mysqldump")
    create.add_argument("--keep", type=int, help="keep the newest N for this source (default: all)")
    verify_cmd = commands.add_parser("verify", help="check the encrypted snapshot's SHA-256")
    load = commands.add_parser("restore", help="import into a dedicated offline MySQL sandbox")
    load.add_argument("--identity", type=Path, required=True, help="offline age identity file")
    load.add_argument("--socket", type=Path, required=True)
    load.add_argument("--mysql", default="mysql")
    for cmd in (load, create):
        cmd.add_argument("--database", required=True)
        cmd.add_argument("--defaults-file", type=Path, required=True, help="absolute MySQL client option file")
    for cmd in (load, verify_cmd):
        cmd.add_argument("snapshot", type=Path)
    args = parser.parse_args()
    os.umask(0o077)
    os.environ.pop("MYSQL_PWD", None)
    os.environ["MYSQL_TEST_LOGIN_FILE"] = "/dev/null/none"
    if args.action == "backup":
        return backup(args)
    with (args.snapshot / DUMP).open("rb") as file:
        verify(args.snapshot, file)
        if args.action == "restore":
            restore(args, file)
        else:
            print("SHA-256 OK")


if __name__ == "__main__":
    try:
        main()
    except BackupError as error:
        sys.exit(str(error))
    except OSError as error:
        sys.exit(f"backup tool I/O failure (errno {error.errno})")
