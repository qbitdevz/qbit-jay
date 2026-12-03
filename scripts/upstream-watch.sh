#!/bin/sh
# Read-only watch of upstream Engram (spec 6.1, monthly review).
#
# Fetches upstream into FETCH_HEAD (--no-tags, so Engram's v0.1.0 ... v3.x tags
# never collide with qbit-jay's), never merges, never creates a branch, tag or
# remote, and prints the upstream commits made since the last reviewed one,
# highlighting subjects that mention fix, security, CVE or bug. The last
# reviewed commit is recorded in docs/qbit/UPSTREAM-WATCH.md, in the line
#   Last reviewed upstream commit: <sha>
#
# Usage: scripts/upstream-watch.sh
# Environment (all optional):
#   UPSTREAM_WATCH_URL     repository to read (default: Engram on GitHub)
#   UPSTREAM_WATCH_BRANCH  branch to read (default: main)
#   UPSTREAM_WATCH_FILE    record file (default: docs/qbit/UPSTREAM-WATCH.md)
# Exit: 0 on success (even with no new commits), 1 on a setup or fetch error.
set -eu

URL="${UPSTREAM_WATCH_URL:-https://github.com/Gentleman-Programming/engram}"
BRANCH="${UPSTREAM_WATCH_BRANCH:-main}"

ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"
FILE="${UPSTREAM_WATCH_FILE:-docs/qbit/UPSTREAM-WATCH.md}"

if [ ! -f "$FILE" ]; then
  echo "upstream-watch: record file $FILE not found" >&2
  exit 1
fi

LAST="$(sed -n 's/^Last reviewed upstream commit:[[:space:]]*`\{0,1\}\([0-9a-fA-F]\{7,40\}\).*$/\1/p' "$FILE" | head -n 1)"
if [ -z "$LAST" ]; then
  echo "upstream-watch: no 'Last reviewed upstream commit: <sha>' line in $FILE" >&2
  exit 1
fi

if ! git fetch --quiet --no-tags "$URL" "$BRANCH"; then
  echo "upstream-watch: could not fetch $BRANCH from $URL" >&2
  exit 1
fi
HEAD_SHA="$(git rev-parse FETCH_HEAD)"

if ! git cat-file -e "${LAST}^{commit}" 2>/dev/null; then
  echo "upstream-watch: last reviewed commit $LAST is not in the repository history" >&2
  exit 1
fi

echo "Upstream:           $URL ($BRANCH)"
echo "Last reviewed:      $LAST"
echo "Upstream now at:    $HEAD_SHA"

COUNT="$(git rev-list --count "${LAST}..${HEAD_SHA}")"
if [ "$COUNT" -eq 0 ]; then
  echo "No new upstream commits since the last review."
  exit 0
fi

LOG="$(git log --no-merges --format='%h %ad %an: %s' --date=short "${LAST}..${HEAD_SHA}")"

echo
echo "$COUNT new upstream commit(s) since the last review."
echo
echo "== Candidates: subjects mentioning fix, security, CVE or bug =="
# Match on the subject only (after the first ": "), at word starts, so author
# names and words like "prefix" or "debug" do not flag a commit.
FLAGGED="$(printf '%s\n' "$LOG" | awk '{ s = $0; sub(/^[^:]*: /, "", s); if (tolower(s) ~ /(^|[^a-z])(fix|secur|cve|bug)/) print }' || true)"
if [ -n "$FLAGGED" ]; then
  printf '%s\n' "$FLAGGED" | sed 's/^/  * /'
else
  echo "  (none)"
fi
echo
echo "== All commits, newest first =="
printf '%s\n' "$LOG" | sed 's/^/    /'
echo
echo "Read-only: nothing was merged or changed. Review the candidates, port what applies"
echo "by hand in a normal pull request that cites the upstream commit, then update"
echo "'Last reviewed upstream commit' in $FILE (see its monthly procedure)."
