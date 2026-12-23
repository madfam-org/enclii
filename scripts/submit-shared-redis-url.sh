#!/usr/bin/env bash
# submit-shared-redis-url.sh — owner-run: files one app's REDIS_URL for the
# shared platform Redis through `enclii secrets intake`. Nobody types it.
#
# Usage:
#   scripts/submit-shared-redis-url.sh APP/api-runtime --check   # read-only
#   scripts/submit-shared-redis-url.sh APP/api-runtime           # submits it
#
# The URL is composed on the cluster host, where the password already is, and
# travels through a pipe into `enclii secrets intake submit --stdin`. It is
# never printed, never an argument, never in a file.
#
# DATABASE NUMBER. Each app takes its own. An app that already has one keeps it,
# so the same command also refreshes the URL after the password changes. A new
# app takes the highest free number, 15 down to 1. "Used" means that Redis holds
# keys there, or that a Secret in the cluster names it: a queue that is empty
# right now has no keys, but its number is taken. 0 is never chosen.
#
# Needs: `ssh ssh.madfam.io`, and an Enclii login that may submit intakes.
# Environment: SSH_HOST (default ssh.madfam.io), ENCLII_PROFILE (default admin).
#
# Last Updated: 2026-12-23
set -euo pipefail

SSH_HOST="${SSH_HOST:-ssh.madfam.io}"
PROFILE="${ENCLII_PROFILE:-admin}"

die() { printf '[FAIL] %s\n' "$*" >&2; exit 1; }

usage() {
  sed -n '5,7p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//' >&2
  exit 2
}

TARGET="${1:-}"
MODE="${2:-submit}"
[ "$#" -ge 1 ] && [ "$#" -le 2 ] || usage
[[ "$TARGET" =~ ^[a-z0-9][a-z0-9-]*/api-runtime$ ]] || usage
case "$MODE" in submit | --check) ;; *) usage ;; esac

# The program that runs on the host. stdout carries the one KEY=VALUE line and
# nothing else; every message goes to stderr.
read -r -d '' REMOTE <<'REMOTE' || true
set -euo pipefail
set +x
K() { sudo -n kubectl "$@"; }
say() { printf '%s\n' "$*" >&2; }

PW="$(K -n data get secret redis-auth -o 'jsonpath={.data.redis-password}' | base64 -d)"
[ -n "$PW" ] || { say "[FAIL] data/redis-auth holds no redis-password"; exit 1; }

# The password goes in on stdin, so this also proves that Redis accepts it.
KEYSPACE="$(printf '%s\n' "$PW" | K -n data exec -i deploy/redis -- sh -c \
  'IFS= read -r REDISCLI_AUTH; export REDISCLI_AUTH; redis-cli INFO keyspace' 2>/dev/null)" || KEYSPACE=""
case "$KEYSPACE" in
  *'# Keyspace'*) ;;
  *) say "[FAIL] Redis did not accept the password in data/redis-auth"; exit 1 ;;
esac

# Numbers named by the Secrets of the cluster. Prints numbers and namespaces only.
CLAIMS="$(K get secrets -A -o json | python3 -c '
import base64, json, re, sys
url = re.compile(r"rediss?://(?:[^@\s/]*@)?redis\.data(?:\.svc(?:\.cluster\.local)?)?(?::\d+)?/(\d+)")
for item in json.load(sys.stdin)["items"]:
    if item.get("type", "").startswith("helm.sh/"):
        continue
    meta = item["metadata"]
    for value in (item.get("data") or {}).values():
        for number in url.findall(base64.b64decode(value).decode("utf-8", "ignore")):
            print(number, meta["namespace"], meta["name"])
' | sort -u)"

NUMBER="$(printf '%s\n--\n%s\n' "$KEYSPACE" "$CLAIMS" | python3 -c '
import re, sys
app = sys.argv[1]
keyspace, claims = sys.stdin.read().split("\n--\n", 1)
used = {int(n): {"holds keys"} for n in re.findall(r"^db(\d+):", keyspace, re.M)}
own = set()
for line in claims.split("\n"):
    if not line.strip():
        continue
    number, namespace, name = line.split()
    used.setdefault(int(number), set()).add(namespace)
    if namespace == app and name.endswith("-api-runtime"):
        own.add(int(number))
for number in sorted(used):
    print("  %2d  %s" % (number, ", ".join(sorted(used[number]))), file=sys.stderr)
if len(own) > 1:
    sys.exit("[FAIL] %s names more than one number: %s" % (app, sorted(own)))
free = [n for n in range(15, 0, -1) if n not in used]
if own:
    print(own.pop())
elif free:
    print(free[0])
else:
    sys.exit("[FAIL] no free database number from 1 to 15")
' "$APP")"
say "[INFO] $APP takes database $NUMBER"

if [ "$MODE" = "--check" ]; then
  exit 0
fi
printf '%s' "$PW" | python3 -c '
import sys, urllib.parse
password = urllib.parse.quote(sys.stdin.read(), safe="")
print("redis_url=redis://:%s@redis.data.svc.cluster.local:6379/%s" % (password, sys.argv[1]))
' "$NUMBER"
REMOTE

on_host() {
  # The program arrives on stdin, so nothing in it is an ssh argument. The
  # braces make bash read all of it first: no command can swallow the rest.
  # TARGET and MODE were validated above: no quoting can break out.
  printf "{\nAPP='%s'\nMODE='%s'\n%s\n}\n" "${TARGET%%/*}" "$MODE" "$REMOTE" | ssh "$SSH_HOST" bash -s
}

if [ "$MODE" = "--check" ]; then
  echo "[INFO] database numbers in use on the shared Redis:" >&2
  on_host
  echo "[INFO] read-only: nothing was submitted" >&2
  exit 0
fi

# Fail before touching the host when Enclii would refuse the submission.
TARGETS="$(enclii --profile "$PROFILE" secrets intake targets)" ||
  die "Enclii does not answer for profile '$PROFILE'. Sign in: enclii --profile $PROFILE login --prompt login"
printf '%s\n' "$TARGETS" | grep -Eq "(^|[^a-z0-9/-])${TARGET}([^a-z0-9/-]|\$)" ||
  die "Enclii does not know the target $TARGET yet: its registry entry is not deployed"

echo "[INFO] database numbers in use on the shared Redis:" >&2
on_host | enclii --profile "$PROFILE" secrets intake submit "$TARGET" --stdin \
  --reason "shared platform Redis URL with the app's own database number"
echo "[OK] submitted. If it says external_secret_refreshed: false, the app's ExternalSecret does not exist yet: expected." >&2
