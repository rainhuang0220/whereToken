"""Offline fixtures. Set WT_TEST_BACKUP_MYSQL=1 for a disposable local server."""
import os
from pathlib import Path
import shlex
import subprocess as sp
import sys
import tempfile
import time
import unittest

TOOL = Path(__file__).resolve().with_name("hosted_backup.py")


class Base(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="wt-db-", dir="/tmp")
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name)
        self.env = {"PATH": os.environ["PATH"], "HOME": tmp.name, "MYSQL_TEST_LOGIN_FILE": "/dev/null/none"}
        self.output = self.base / "backups"
        self.config = self.base / "client.cnf"
        self.config.write_text("[client]\n")
        self.config.chmod(0o600)
        self.identity = self.base / "offline.key"
        self.recipient = "age1" + "a" * 58

    def invoke(self, *args, fail=False):
        result = sp.run([sys.executable, TOOL, *args], env=self.env, capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode == 0, not fail, result.stderr)
        return result

    def backup(self, *options, fail=False):
        result = self.invoke("backup", "--database", "sample", "--output", self.output,
                             "--defaults-file", self.config, "--recipient", self.recipient, *options, fail=fail)
        return result if fail else Path(result.stdout.strip())


class OfflineTests(Base):
    def setUp(self):
        super().setUp()
        self.env["PATH"] = str(self.base)
        self.helper("mysqldump", """
import os, sys
assert '--set-gtid-purged=OFF' in sys.argv
assert '--single-transaction' in sys.argv and '--quick' in sys.argv
assert sys.argv[1].startswith('--defaults-file=')
assert os.environ.get('MYSQL_PWD') is None
print('-- MySQL dump fixture')
if os.getenv('GTID'):
    print("SET @@GLOBAL.GTID_PURGED='sample';")
print('CREATE TABLE records (value text);')
print("INSERT INTO records VALUES ('PRIVATE_FIXTURE');")
if not os.getenv('TRUNCATE'):
    print('-- Dump completed on 2026-01-01 00:00:00')
if os.getenv('FAIL_DUMP'):
    sys.exit('PRIVATE_FIXTURE')
""")
        # A non-reversible stub for pipeline failure tests. Actual encryption
        # and decryption are exercised in the opt-in integration test.
        self.helper("age", """
import sys, os
assert '-e' in sys.argv
sys.stdin.buffer.read()
print('age-encryption.org/v1')
print('stub')
if os.getenv('FAIL_AGE'):
    sys.exit('PRIVATE_FIXTURE')
""")

    def helper(self, name, source):
        path = self.base / name
        path.write_text("#!" + sys.executable + "\n" + source)
        path.chmod(0o700)

    def test_atomic_failure_preserves_old_snapshot(self):
        old = self.backup()
        for flag in ("FAIL_DUMP", "FAIL_AGE", "TRUNCATE", "GTID"):
            with self.subTest(flag=flag):
                self.env[flag] = "1"
                failure = self.backup("--keep", "1", fail=True)
                del self.env[flag]
                self.assertNotIn("PRIVATE_FIXTURE", failure.stdout + failure.stderr)
                self.assertEqual(list(self.output.iterdir()), [old])

    def test_default_keep_all_then_scoped_retention_and_tamper(self):
        oldest = self.backup()
        other = self.backup("--recipient", "age1" + "b" * 58)
        second = self.backup()
        self.assertTrue(oldest.exists())
        unrelated = self.output / "unrelated"
        unrelated.mkdir()
        latest = self.backup("--keep", "2")
        self.assertFalse(oldest.exists())
        self.assertEqual(set(self.output.iterdir()), {latest, second, unrelated, other})
        self.assertEqual(latest.stat().st_mode & 0o777, 0o700)
        self.invoke("verify", latest)
        ciphertext = latest / "dump.sql.age"
        self.assertNotIn(b"PRIVATE_FIXTURE", ciphertext.read_bytes())
        with ciphertext.open("ab") as file:
            file.write(b"modified")
        self.assertIn("SHA-256 mismatch", self.invoke("verify", latest, fail=True).stderr)
        failed = self.invoke("restore", latest, "--identity", self.identity, "--database", "restore_test",
                             "--defaults-file", self.config, "--socket", self.base / "absent", fail=True)
        self.assertIn("SHA-256 mismatch", failed.stderr)

    def test_reject_unsafe_input(self):
        self.backup("--keep", "0", fail=True)
        self.backup("--database", "--all-databases", fail=True)
        self.config.chmod(0o644)
        self.backup(fail=True)
        self.assertFalse(self.output.exists())

    def test_ssh_arguments_without_connecting(self):
        # Only the test directory is on PATH. No OpenSSH process is started.
        self.helper("ssh", """
import json, sys
from pathlib import Path
Path(__file__).with_name('args').write_text(json.dumps(sys.argv[1:]))
sys.exit(1)
""")
        self.backup("--ssh", "user@example.invalid", "--identity-file", self.config,
                    "--ssh-port", "2222", "--defaults-file", "/safe dir/x'; false", fail=True)
        import json
        args = json.loads((self.base / "args").read_text())
        for opt in ("BatchMode=yes", "StrictHostKeyChecking=yes", "UseKeychain=no",
                    "ClearAllForwardings=yes", "ForwardAgent=no", "IdentitiesOnly=yes"):
            self.assertIn(opt, args)
        self.assertEqual(args[-2], "user@example.invalid")
        self.assertIn("--defaults-file=/safe dir/x'; false", shlex.split(args[-1]))
        self.assertIn("--set-gtid-purged=OFF", shlex.split(args[-1]))


@unittest.skipUnless(os.environ.get("WT_TEST_BACKUP_MYSQL") == "1", "opt-in isolated MySQL test")
class MySQLRoundTrip(Base):
    def test_round_trip(self):
        socket = self.base / "isolated.sock"
        pidfile = self.base / "test.pid"
        server = ["mysqld", "--no-defaults", "--skip-networking", "--mysqlx=OFF",
                  "--secure-file-priv=NULL", f"--datadir={self.base}/db", f"--socket={socket}",
                  f"--pid-file={pidfile}", f"--log-error={self.base}/test.log"]
        admin = ["mysql", "--no-defaults", "--protocol=SOCKET", "--host=localhost",
                 f"--socket={socket}", "--user=root", "-BN", "-e"]
        sp.run(server + ["--initialize-insecure"], env=self.env, check=True, timeout=90)
        process = sp.Popen(server, env=self.env)

        def query(statement):
            return sp.check_output([*admin, statement], env=self.env, timeout=10).strip()

        def shutdown():
            if process.poll() is None and pidfile.read_text().strip() == str(process.pid):
                query("SHUTDOWN")
            process.wait(timeout=30)
        self.addCleanup(shutdown)
        for _ in range(300):
            self.assertIsNone(process.poll())
            if socket.is_socket() and pidfile.exists():
                break
            time.sleep(0.1)
        else:
            self.fail("private server did not start")
        query("""CREATE DATABASE sample;
            CREATE DATABASE restore_test;
            CREATE TABLE sample.records (id INT PRIMARY KEY, b BINARY(4), s TEXT)
            ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
            INSERT INTO sample.records VALUES (1, 0x00ff0001, 'sample'),(2, 0xabcdef01, '用量');
            CREATE USER 'reader'@'localhost';
            GRANT SELECT ON sample.* TO 'reader'@'localhost';
            CREATE USER 'writer'@'localhost';
            GRANT SELECT, INSERT, CREATE, ALTER, INDEX ON restore_test.* TO 'writer'@'localhost';""")
        self.config.write_text(f"[client]\nuser=reader\nprotocol=SOCKET\nsocket={socket}\n")
        sp.run(["age-keygen", "-o", self.identity], env=self.env, stderr=sp.DEVNULL, check=True)
        self.recipient = sp.check_output(["age-keygen", "-y", self.identity], env=self.env, text=True).strip()
        snapshot = self.backup()
        self.invoke("verify", snapshot)
        self.config.write_text("[client]\nuser=writer\n")
        restore = ("restore", snapshot, "--identity", self.identity, "--socket", socket,
                   "--defaults-file", self.config, "--database", "restore_test")
        self.invoke(*restore)
        self.assertIn("empty isolated", self.invoke(*restore, fail=True).stderr)
        self.assertEqual(query("SELECT id, HEX(b), HEX(s) FROM restore_test.records ORDER BY id"),
                         query("SELECT id, HEX(b), HEX(s) FROM sample.records ORDER BY id"))


if __name__ == "__main__":
    unittest.main()
