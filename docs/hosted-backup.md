# Encrypted backups for self-hosted Hosted

Run [hosted_backup.py](../scripts/hosted_backup.py) on a Linux or macOS
backup machine. The source can be a local Oracle MySQL database or a host
reachable via OpenSSH. No hostname, account, directory, scheduler or
deployment platform is built in. The script does not change server
configuration or register jobs.

This is a logical backup of **one Hosted database**. It includes sensitive
account, session and usage records. Protect the storage and recovery keys.
Back up deployment secrets separately. The tool does not copy server users,
grants, binlogs, stored procedures, events, triggers or local CLI ledgers.

## Prepare once

- Install Python 3.9+, [age](https://age-encryption.org/) and, for SSH
  sources, OpenSSH. Install a matching Oracle `mysqldump` on the source.
  The restore host needs `age` and `mysql`. MariaDB dump formats are outside
  this workflow.
- On an **offline recovery machine**, run `age-keygen -o /private/recovery.key`
  in a protected directory. Store the private identity offline with a second
  recoverable copy. Verify the recipient with
  `age-keygen -y /private/recovery.key` and transfer only that public
  `age1…` value to the backup machine. Protect it against replacement.
- On the source, provision a dedicated account with SELECT across all tables
  of the Hosted schema. Prefer local socket authentication. Use a trusted
  owner-only MySQL client options file (mode 0600). Keep it outside source
  control. Example for an account mapped by the database administrator:

```ini
[client]
user=backup_reader
protocol=SOCKET
socket=/path/to/mysql.sock
```

Use only connection options. For TCP connections use authenticated TLS
with a verified server identity. Do not pass passwords in commands, scheduler
files or environment variables. If a password is required, provision the
protected client file through a separate secret manager. Avoid included
files, client startup commands and dump switches. The script supplies the
file explicitly, ignores inherited MYSQL_PWD and bypasses login-path files.
Provision remote file permissions on the remote host.

## Back up

Use a dedicated private output directory (0700), outside any repository,
served directory or public sync folder. The tool creates it if absent.
With `RECIPIENT` set to the verified public value:

```sh
python3 scripts/hosted_backup.py backup \
  --database hosted --defaults-file /private/reader.cnf \
  --recipient "$RECIPIENT" --output /private/backups
```

To pull a remote snapshot, add `--ssh backup@db.example.org` or a trusted SSH
alias. The absolute `--defaults-file` and optional `--mysqldump` path then
refer to **the source**. Optional `--identity-file /private/ssh-key` and
`--ssh-port 2222` refer to the backup machine's existing SSH setup. Confirm
the host key through a trusted channel beforehand. SSH runs in batch mode,
requires a known host key, and disables forwarding, keychain lookup and
connection sharing. Use a dedicated restricted account and trusted SSH
configuration. Never relax host verification for an unattended job.

The [MySQL consistent snapshot](https://dev.mysql.com/doc/refman/8.4/en/mysqldump.html)
uses `--single-transaction --quick`. Hosted tables must use InnoDB. Avoid
DDL and migrations for the entire dump. GTID state and drop-table statements
are disabled. The SQL stream goes directly to age without a plaintext
temporary file. The script checks framing, a table definition, completion
and both exit codes before renaming a private staging directory into place.
One writer per output directory is allowed. A hard crash may leave a hidden
`.partial-*` directory. Exclude those from replication.

A successful backup prints a snapshot directory containing `dump.sql.age`
and `SHA256SUMS`. Check the exit code, then verify after copying:

```sh
python3 scripts/hosted_backup.py verify /private/backups/SNAPSHOT
```

Default retention keeps everything. Optional `--keep 14` retains the latest
14 snapshots including the new one after each successful backup. The scope
uses the database name, client options path, SSH alias and port, and age
recipient. Use separate destinations if an alias or options file changes
which server it targets. Key rotation starts a new series. Keep old recovery
keys until all old backups expire. A retention error can leave the new
snapshot in place and returns failure. Maintain a second offline or immutable
copy and monitor age, exit status, storage capacity and restore drills.

## Offline recovery drill

SHA‑256 detects corruption. Anyone with the public recipient could create
a different encrypted dump and checksum. Verify provenance using trusted
storage or an independently retained authenticated digest. Import only
trusted snapshots. A SQL dump is executable input.

1. On a separate, disposable machine, start a compatible MySQL instance
   with networking disabled (`--skip-networking`), a private Unix socket and
   no application clients. Pre-create an empty database named `restore_…`,
   such as `restore_drill`. Use a dedicated account scoped to that schema
   with SELECT, CREATE, INSERT, ALTER and INDEX. Never use production
   credentials, an administrator account, or a forwarded socket.
2. Prepare a local, owner-only connection file and the offline age identity.
   The command requires all target options explicitly. It checks the checksum,
   decrypts and validates the complete stream before connecting, then checks
   isolation and emptiness before streaming a second decryption into MySQL.

```sh
python3 scripts/hosted_backup.py restore /private/backups/SNAPSHOT \
  --identity /private/recovery.key --defaults-file /private/restore.cnf \
  --socket /private/drill.sock --database restore_drill
```

3. Compare schema, expected row counts and representative totals against
   independent records for that snapshot. MySQL DDL can partially commit.
   On any failure discard the isolated instance and retry in a fresh one.
   Production cutover, application secrets and session invalidation require
   a separately reviewed recovery plan.

## Optional scheduling

Create a local wrapper outside the repository (for example
`/opt/backup/run-hosted`) containing the tested backup command with absolute
paths, an explicit PATH for dependencies and the **public** recipient.
Propagate its exit status. Choose one scheduler and configure alerts.
The following examples do nothing until installed by the operator.

**cron**, daily at 03:15 in the scheduler's time zone:

```cron
15 3 * * * /opt/backup/run-hosted
```

**systemd user units**, `hosted-backup.service` and `hosted-backup.timer`:

```ini
[Service]
Type=oneshot
ExecStart=/opt/backup/run-hosted
UMask=0077
```

```ini
[Timer]
OnCalendar=*-*-* 03:15:00
Persistent=true

[Install]
WantedBy=timers.target
```

**macOS launchd** user agent example:

```xml
<plist version="1.0"><dict>
  <key>Label</key><string>org.example.hosted-backup</string>
  <key>ProgramArguments</key><array><string>/opt/backup/run-hosted</string></array>
  <key>StartCalendarInterval</key><dict>
    <key>Hour</key><integer>3</integer>
    <key>Minute</key><integer>15</integer>
  </dict>
</dict></plist>
```

## Test without production access

```sh
python3 -B scripts/hosted_backup_test.py -v
WT_TEST_BACKUP_MYSQL=1 python3 -B scripts/hosted_backup_test.py -v
```

The first command uses local fixtures, including a stand-in SSH executable.
The opt-in test additionally requires a non-root user, Oracle MySQL 8.4+
server and clients, age and age-keygen on PATH. It initializes a temporary
network-disabled server, exercises a round trip with disposable keys and
synthetic rows, rejects repeat import and closes its own instance.
