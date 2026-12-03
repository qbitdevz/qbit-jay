#!/usr/bin/env bash
# E4 (saving) baseline: replays the synthetic save stream through the MCP
# mem_save handler on upstream Engram unchanged and on the fork, alternating,
# on the same machine.
#
# Usage: scripts/qbit/e4-baseline.sh <upstream-repo-or-url> <upstream-ref> <fork-checkout> <work-dir>
#
# Upstream does not contain the eval package. The E4 files (internal/qbit/eval/
# e4*.go and testdata/e4_heldout.json) import only the store, the MCP package
# and the standard library, so only they are copied into a temporary clone of
# <upstream-ref>, with one mechanical adaptation: the module path of the two
# imports. Nothing else changes and the upstream clone is never pushed. The
# fork is measured from a copy of <fork-checkout> that keeps its .git (a clone with its own .git, not a git worktree, whose .git is a file): without it project detection spawns `git rev-parse` on every save and the fork looks 13 % slower than it is (BASELINE, "The +13.7 % was the harness"). QBIT_JAY_SAVE_DEDUPE (off, candidates, auto) passes through to both trees; upstream ignores it.
#
# Every run uses a throwaway HOME, USERPROFILE, data and agent directories and
# QBIT_JAY_NO_IMPORT=1: nothing of the real ~/.engram, ~/.qbit-jay or ~/.pi is
# touched. Results (text log and JSON per run) go to <work-dir>/out. Run it from
# the Linux filesystem (WSL: not under /mnt/c). Environment:
#   QBIT_JAY_GOROOT        Go toolchain root (default $HOME/sdk/go1.26.11)
#   QBIT_JAY_EVAL_ROUNDS   alternating rounds, fork first then upstream (default 2)
#   QBIT_JAY_E4_ROUNDS     replays per run; latency pools them (default 3)
#   QBIT_JAY_E4_BACKGROUND unrelated rows in the database before the stream (default 2000)
#   QBIT_JAY_E4_FAMILIES   families of the dev stream (default 60)
#   QBIT_JAY_E4_COMPACT    off: leave the FTS5 index as loaded (default: compact it first where the tree can)
set -uo pipefail
export LC_ALL=C

up_src="${1:?upstream repository path or URL}"
up_ref="${2:?upstream git ref}"
fork_src="${3:?fork checkout}"
work="${4:?work directory}"
go_root="${QBIT_JAY_GOROOT:-$HOME/sdk/go1.26.11}"
rounds="${QBIT_JAY_EVAL_ROUNDS:-2}"
case "${rounds}" in
'' | *[!0-9]* | 0) echo "QBIT_JAY_EVAL_ROUNDS must be a positive integer, got '${rounds}'" >&2; exit 2 ;;
esac

export PATH="${go_root}/bin:${PATH}"
export GOTOOLCHAIN=local
# The runs get a throwaway HOME, so pin the Go caches to the real ones first.
GOMODCACHE="$(go env GOMODCACHE)"
GOCACHE="$(go env GOCACHE)"
export GOMODCACHE GOCACHE
mkdir -p "${work}"
work="$(cd "${work}" && pwd)"
out="${work}/out"
mkdir -p "${out}" "${work}/tmp"
export TMPDIR="${work}/tmp"

up="${work}/upstream"
fork="${work}/fork"
if [ ! -d "${up}/.git" ]; then
	git -c safe.directory='*' clone --quiet --no-hardlinks "${up_src}" "${up}" || exit 1
fi
git -c safe.directory='*' -C "${up}" checkout --quiet --detach "${up_ref}" || exit 1

# Start from an empty fork tree so files removed from the checkout are not measured.
rm -rf "${fork}"
mkdir -p "${fork}"
(cd "${fork_src}" && tar -cf - .) | tar -xf - -C "${fork}" || exit 1

# The E4 files alone into the upstream clone, adapted.
rm -rf "${up}/internal/qbit"
mkdir -p "${up}/internal/qbit/eval/testdata"
cp "${fork}"/internal/qbit/eval/e4*.go "${up}/internal/qbit/eval/" || exit 1
cp "${fork}/internal/qbit/eval/testdata/e4_heldout.json" "${up}/internal/qbit/eval/testdata/" || exit 1
sed -i 's#github.com/qbitdevz/qbit-jay/#github.com/Gentleman-Programming/engram/v3/#' "${up}"/internal/qbit/eval/e4*.go
if grep -rq 'github.com/qbitdevz/qbit-jay/' "${up}/internal/qbit/eval"; then
	echo "upstream adaptation incomplete: fork-only references remain in ${up}/internal/qbit/eval" >&2
	exit 1
fi

up_commit="$(git -c safe.directory='*' -C "${up}" rev-parse --short HEAD)"
fork_commit="${QBIT_JAY_EVAL_COMMIT:-$(git -c safe.directory='*' -C "${fork_src}" rev-parse --short HEAD 2>/dev/null || echo unknown)}"

n=0
failed=0
for _ in $(seq "${rounds}"); do
	for tree in fork upstream; do
		n=$((n + 1))
		dir="${fork}"
		commit="${fork_commit}"
		if [ "${tree}" = upstream ]; then
			dir="${up}"
			commit="${up_commit}"
		fi
		echo "run ${n}: ${tree} (${commit})"
		iso="$(mktemp -d "${work}/tmp/iso-XXXXXX")"
		mkdir -p "${iso}/home" "${iso}/data" "${iso}/pi"
		(cd "${dir}" && HOME="${iso}/home" USERPROFILE="${iso}/home" QBIT_JAY_DATA_DIR="${iso}/data" \
			ENGRAM_DATA_DIR="${iso}/data" PI_CODING_AGENT_DIR="${iso}/pi" QBIT_JAY_NO_IMPORT=1 \
			QBIT_JAY_E4=1 QBIT_JAY_EVAL_LABEL="${tree}" QBIT_JAY_EVAL_COMMIT="${commit}" \
			QBIT_JAY_E4_JSON="${out}/e4-${tree}-${n}.json" \
			go test -tags eval -count=1 -timeout 120m ./internal/qbit/eval/ -run 'TestE4$' -v) \
			>"${out}/e4-${tree}-${n}.log" 2>&1
		rc=$?
		rm -rf "${iso}"
		echo "  exit ${rc} -> ${out}/e4-${tree}-${n}.log"
		if [ "${rc}" -ne 0 ]; then failed=$((failed + 1)); fi
	done
done

if [ "${failed}" -ne 0 ]; then
	echo "${failed} of ${n} runs failed; see the logs in ${out}" >&2
	exit 1
fi
