#!/usr/bin/env bash
# Wait until the live API answers from the build that was just pinned.
#
#   WANT_COMMIT=<40-hex sha> GITHUB_REPOSITORY=owner/name scripts/verify-api-rollout.sh
#
# A digest pin is a request to deploy, not a deployment: GitOps still has to
# sync it and the new pods have to become ready. The API reports the commit its
# image was built from in `/health/public`, so the question "is it running?" is
# answered from outside the cluster, with no cluster credential.
#
#   exit 0  the API answered from WANT_COMMIT, or from a later build that
#           contains it, on STABLE_READS reads in a row (more than one replica
#           answers, and during a rollout the old ones still do)
#   exit 1  it did not within ATTEMPTS x INTERVAL seconds
#   exit 2  called with an unusable WANT_COMMIT
set -euo pipefail

HEALTH_URL="${HEALTH_URL:-https://api.enclii.dev/health/public}"
ATTEMPTS="${ATTEMPTS:-48}"
INTERVAL="${INTERVAL:-15}"
STABLE_READS="${STABLE_READS:-4}"
WANT_COMMIT="${WANT_COMMIT:-}"

if ! [[ "$WANT_COMMIT" =~ ^[0-9a-f]{40}$ ]]; then
  echo "::error::verify-api-rollout: WANT_COMMIT must be a full commit SHA"
  exit 2
fi

# contains <commit>: is WANT_COMMIT part of the history of <commit>?
# A lookup that fails is "no": it is asked again on the next read, and never
# taken as a pass.
contains() {
  local status
  status=$(gh api "repos/${GITHUB_REPOSITORY}/compare/${WANT_COMMIT}...$1" --jq .status 2>/dev/null) || return 1
  [ "$status" = "ahead" ]
}

stable=0
seen="nothing"
for ((attempt = 1; attempt <= ATTEMPTS; attempt++)); do
  body=$(curl -sS --max-time 10 "$HEALTH_URL" 2>/dev/null) || body=""
  commit=$(jq -r '.commit // ""' <<< "$body" 2>/dev/null) || commit=""
  # Data from the network: only a SHA is ever used or printed.
  [[ "$commit" =~ ^[0-9a-f]{40}$ ]] || commit=""

  if [ -n "$commit" ] && { [ "$commit" = "$WANT_COMMIT" ] || contains "$commit"; }; then
    stable=$((stable + 1))
    seen="$commit"
    if [ "$stable" -ge "$STABLE_READS" ]; then
      if [ "$commit" = "$WANT_COMMIT" ]; then
        echo "The API runs ${WANT_COMMIT:0:8} (${stable} reads in a row)."
      else
        echo "::notice::The API runs ${commit:0:8}, a later build that contains ${WANT_COMMIT:0:8}."
      fi
      exit 0
    fi
  else
    stable=0
    seen="${commit:-no commit}"
    echo "read ${attempt}/${ATTEMPTS}: ${seen:0:9}, waiting for ${WANT_COMMIT:0:8}"
  fi
  [ "$attempt" -lt "$ATTEMPTS" ] && sleep "$INTERVAL"
done

echo "::error title=The pinned API image is not running::${WANT_COMMIT:0:8} was pinned, and the API did not answer from it within $((ATTEMPTS * INTERVAL)) seconds. Last read: ${seen:0:9}."
exit 1
