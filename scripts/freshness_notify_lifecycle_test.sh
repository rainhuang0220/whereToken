#!/bin/bash
# Issue lifecycle against a fake gh. No live repository writes.
# first alert -> same alert -> new class -> partial recovery -> full recovery,
# then a repeated pages state and a failed GitHub API call.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
store="$tmp/issues"
log="$tmp/ops"
: > "$store"
: > "$log"
mkdir -p "$tmp/bin"

cat > "$tmp/bin/gh" << 'EOF'
#!/usr/bin/env python3
import json
import os
import sys
from pathlib import Path

if os.environ.get("GH_FAKE_FAIL") == "1":
    sys.exit(1)

store = Path(os.environ["GH_FAKE_STORE"])
ops = Path(os.environ["GH_FAKE_LOG"])


def rows():
    if not store.exists():
        return []
    found = []
    for line in store.read_text(encoding="utf-8").splitlines():
        if line:
            found.append((line.split("\t", 3) + [""])[:4])
    return found


def save(found):
    store.write_text("".join("\t".join(row) + "\n" for row in found), encoding="utf-8")


def note(text):
    with ops.open("a", encoding="utf-8") as handle:
        handle.write(text + "\n")


args = sys.argv[1:]
if args[:2] == ["issue", "list"]:
    state = "open"
    if "--state" in args:
        state = args[args.index("--state") + 1]
    payload = [{"number": int(n), "title": title}
               for n, row_state, title, _classes in rows() if row_state == state]
    print(json.dumps(payload))
    sys.exit(0)
if args[:2] == ["issue", "view"]:
    number = args[2]
    body = ""
    for n, _state, _title, classes in rows():
        if n == number:
            body = "classes: %s\n" % classes
    print(json.dumps({"body": body}))
    sys.exit(0)
if args[:2] == ["issue", "create"]:
    title = args[args.index("--title") + 1]
    body = args[args.index("--body") + 1]
    classes = ""
    for line in body.splitlines():
        if line.startswith("classes:"):
            classes = line.split(":", 1)[1].strip()
    found = rows()
    number = str(len(found) + 1)
    found.append((number, "open", title, classes))
    save(found)
    note("create %s %s" % (number, classes))
    print("https://example.test/issues/%s" % number)
    sys.exit(0)
if args[:2] == ["issue", "edit"]:
    number = args[2]
    body = args[args.index("--body") + 1]
    classes = ""
    for line in body.splitlines():
        if line.startswith("classes:"):
            classes = line.split(":", 1)[1].strip()
    found = []
    for n, state, title, old in rows():
        if n == number:
            note("edit %s %s" % (number, classes))
            old = classes
        found.append((n, state, title, old))
    save(found)
    sys.exit(0)
if args[:2] == ["issue", "close"]:
    number = args[2]
    if "--comment" in args:
        note("comment %s" % number)
    found = []
    closed = False
    for n, state, title, classes in rows():
        if n == number and state == "open":
            state = "closed"
            closed = True
            note("close %s" % number)
        found.append((n, state, title, classes))
    if not closed:
        sys.exit(1)
    save(found)
    sys.exit(0)
if args[:2] == ["issue", "reopen"]:
    number = args[2]
    found = []
    for n, state, title, classes in rows():
        if n == number and state == "closed":
            state = "open"
            note("reopen %s" % number)
        found.append((n, state, title, classes))
    save(found)
    sys.exit(0)
sys.stderr.write("unexpected gh %s\n" % " ".join(args))
sys.exit(2)
EOF
chmod +x "$tmp/bin/gh"

export PATH="$tmp/bin:$PATH"
export GH_FAKE_STORE="$store"
export GH_FAKE_LOG="$log"
export GITHUB_REPOSITORY="example/whereToken"

ops() { grep -c "^$1 " "$log" || true; }
open_titles() { awk -F '\t' '$2=="open"{print $3" "$4}' "$store"; }

run_decide() {
  local want="$1"
  shift
  set +e
  out="$(bash "$ROOT/scripts/freshness_decide.sh" "$@")"
  code=$?
  set -e
  if [ "$code" != "$want" ]; then
    printf '%s\n' "$out" >&2
    echo "exit $code want $want" >&2
    exit 1
  fi
  printf '%s\n' "$out"
}

# 1. First business alert. Pages is only waiting on a deploy, so it is not an issue.
out="$(run_decide 0 --actions-class collection_stale --pages-alert pending)"
printf '%s\n' "$out" | grep -q 'freshness_outcome=degraded'
printf '%s\n' "$out" | grep -q 'surface=actions opened'
printf '%s\n' "$out" | grep -q 'pages=pending'
printf '%s\n' "$out" | grep -q 'pages_notify=skipped'
[ "$(ops create)" = "1" ]
[ "$(ops comment)" = "0" ]
[ "$(ops edit)" = "0" ]

# 2. The same alert again does not comment or rewrite the issue.
out="$(run_decide 0 --actions-class collection_stale --pages-alert pending)"
printf '%s\n' "$out" | grep -q 'already-open'
[ "$(ops create)" = "1" ]
[ "$(ops comment)" = "0" ]
[ "$(ops edit)" = "0" ]

# 3. A new pages failure opens that surface once.
out="$(run_decide 0 --actions-class collection_stale --pages-alert pages_stale)"
printf '%s\n' "$out" | grep -q 'surface=pages opened'
printf '%s\n' "$out" | grep -q 'already-open'
[ "$(ops create)" = "2" ]
[ "$(ops comment)" = "0" ]

# 4. Repeating the same pages state does not write again. This is issue 64's loop.
out="$(run_decide 0 --actions-class collection_stale --pages-alert pages_stale)"
printf '%s\n' "$out" | grep -q 'surface=pages issue=2 already-open'
[ "$(ops edit)" = "0" ]
[ "$(ops comment)" = "0" ]
[ "$(ops reopen)" = "0" ]

# 5. A real class change on the actions issue is one update.
out="$(run_decide 0 --actions-class 'collection_stale wall_stale' --pages-alert pages_stale)"
printf '%s\n' "$out" | grep -q 'surface=actions issue=1 updated'
[ "$(ops edit)" = "1" ]
out="$(run_decide 0 --actions-class 'collection_stale wall_stale' --pages-alert pages_stale)"
printf '%s\n' "$out" | grep -q 'surface=actions issue=1 already-open'
[ "$(ops edit)" = "1" ]

# 6. Pages recovers. The actions issue stays open, and the close is commented once.
out="$(run_decide 0 --actions-class 'collection_stale wall_stale' --pages-alert ok)"
printf '%s\n' "$out" | grep -q 'freshness_outcome=degraded'
printf '%s\n' "$out" | grep -q 'surface=pages$' || printf '%s\n' "$out" | grep -q 'class=ok surface=pages'
[ "$(ops comment)" = "1" ]
open_titles | grep -q 'profile-freshness alert (actions)'
if open_titles | grep -q 'profile-freshness alert (pages)'; then
  echo "partial recovery closed the wrong issue or left pages open" >&2
  exit 1
fi

# 7. Full recovery closes the remaining issue once.
out="$(run_decide 0 --actions-class ok --pages-alert ok)"
printf '%s\n' "$out" | grep -q 'freshness_outcome=ok'
[ "$(ops comment)" = "2" ]
if [ -n "$(open_titles)" ]; then
  echo "full recovery left an issue open" >&2
  open_titles >&2
  exit 1
fi

# 8. A later confirmed pages failure reopens once, without another recovery comment.
out="$(run_decide 0 --actions-class ok --pages-alert pages_stale)"
printf '%s\n' "$out" | grep -q 'reopened'
[ "$(ops comment)" = "2" ]
[ "$(ops reopen)" = "1" ]

# 9. The same reopened state, including a deploy that is only pending, writes nothing.
out="$(run_decide 0 --actions-class ok --pages-alert pages_stale)"
printf '%s\n' "$out" | grep -q 'already-open'
before_edits="$(ops edit)"
before_comments="$(ops comment)"
out="$(run_decide 0 --actions-class ok --pages-alert pending)"
printf '%s\n' "$out" | grep -q 'pages_notify=skipped'
printf '%s\n' "$out" | grep -q 'freshness_outcome=pending'
[ "$(ops edit)" = "$before_edits" ]
[ "$(ops comment)" = "$before_comments" ]
open_titles | grep -q 'profile-freshness alert (pages)'

# 10. A GitHub API failure still fails, and it does not close the open issue.
export GH_FAKE_FAIL=1
out="$(run_decide 1 --actions-class collection_stale --pages-alert pages_stale)"
printf '%s\n' "$out" | grep -q 'freshness_outcome=execution_failed'
unset GH_FAKE_FAIL
open_titles | grep -q 'profile-freshness alert (pages)'
[ "$(ops comment)" = "$before_comments" ]

# 11. A broken pages check fails even when the actions class was recorded.
out="$(run_decide 1 --actions-class ok --pages-alert execution_failed)"
printf '%s\n' "$out" | grep -q 'freshness_outcome=execution_failed'
[ "$(ops comment)" = "$before_comments" ]

echo "freshness notify lifecycle ok"
