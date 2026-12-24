#!/bin/bash
# Record the actions and pages alerts, then exit only for a broken check.
# A confirmed business class that was written to its issue exits 0.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
actions_class=""
pages_alert=""
while [ $# -gt 0 ]; do
  case "$1" in
    --actions-class)
      actions_class="${2:-}"
      shift 2
      ;;
    --pages-alert)
      pages_alert="${2:-}"
      shift 2
      ;;
    *)
      echo "usage: freshness_decide.sh --actions-class CLASS --pages-alert ALERT" >&2
      exit 2
      ;;
  esac
done

notify_token() {
  python3 -c 'import sys
text = sys.stdin.read()
if "lookup-failed" in text:
    print("lookup-failed")
elif "reopened" in text:
    print("reopened")
elif "already-open" in text:
    print("already-open")
elif "updated" in text:
    print("updated")
elif "opened" in text:
    print("opened")
elif "class=ok" in text:
    print("ok")
else:
    print("unknown")'
}

run_notify() {
  local surface="$1" classes="$2" out code
  set +e
  out="$(bash "$HERE/freshness-alert.sh" --surface "$surface" --classes "$classes")"
  code=$?
  set -e
  printf '%s\n' "$out"
  if [ "$code" -ne 0 ]; then
    printf '%s\n' "lookup-failed"
    return 0
  fi
  printf '%s\n' "$out" | notify_token
}

actions_notify="skipped"
if [ -n "$actions_class" ]; then
  actions_result="$(run_notify actions "$actions_class")"
  printf '%s\n' "$actions_result" | sed '$d'
  actions_notify="$(printf '%s\n' "$actions_result" | tail -n 1)"
fi

pages_notify="skipped"
case "$pages_alert" in
  ok|pages_stale)
    pages_result="$(run_notify pages "$pages_alert")"
    printf '%s\n' "$pages_result" | sed '$d'
    pages_notify="$(printf '%s\n' "$pages_result" | tail -n 1)"
    ;;
  pending|unreadable)
    echo "pages_notify=skipped alert=${pages_alert}"
    ;;
  *)
    pages_alert="execution_failed"
    echo "pages_notify=skipped alert=execution_failed"
    ;;
esac

exec python3 "$HERE/freshness_outcome.py" \
  --actions-class "$actions_class" \
  --actions-notify "$actions_notify" \
  --pages-alert "$pages_alert" \
  --pages-notify "$pages_notify"
