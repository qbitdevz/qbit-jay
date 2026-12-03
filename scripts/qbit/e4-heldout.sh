#!/usr/bin/env bash
# E4 held-out set (M9 S4): replays the 150 pinned pairs through MCP mem_save on
# three trees and writes one per-pair JSON each:
#   up        upstream Engram at <up-ref> (E4 files copied in, module path adapted)
#   pre       the fork before M9 at <pre-ref>
#   post      the fork after (<post-ref>), QBIT_JAY_SAVE_DEDUPE=auto
#   post-off  the fork after with QBIT_JAY_SAVE_DEDUPE=off (must equal pre)
#   post-def  the fork after with QBIT_JAY_SAVE_DEDUPE=candidates (what the product does when it is unset since M9 T4; the evaluator itself reads unset as off, so it is passed explicitly)
# Every tree is a real clone WITH a .git (the fork's project detection spawns
# git per save otherwise, see BASELINE "The +13.7 % was the harness"). The E4
# files (internal/qbit/eval/e4*.go and testdata/e4_heldout*.json) of
# <fork-checkout> are copied into every tree, so one evaluator measures all.
# Throwaway HOME, USERPROFILE, QBIT_JAY_DATA_DIR, PI_CODING_AGENT_DIR and
# QBIT_JAY_NO_IMPORT=1: nothing of the real ~/.engram, ~/.qbit-jay or ~/.pi is
# touched; no git init anywhere.
#
# Usage: scripts/qbit/e4-heldout.sh <repo> <up-ref> <pre-ref> <post-ref> <fork-checkout> <work-dir>
# Then:  python3 scripts/qbit/e4-heldout-report.py <work-dir>/out
# Environment: QBIT_JAY_E4_BACKGROUND (default 2000), QBIT_JAY_GOROOT (optional Go root),
#   QBIT_JAY_E4_HELDOUT_RUNS (default "up pre post post-off": which runs to do; post-def is opt-in),
#   QBIT_JAY_E4_HELDOUT_FILE (fixture under testdata, default e4_heldout.json; e4_heldout2.json is the second set),
#   QBIT_JAY_E4_HELDOUT_BLOCK=N (diagnostic order: pairs in blocks of N, files get a -bN suffix)
set -uo pipefail
repo="${1:?repository (a clone holding the three refs)}"
up_ref="${2:?upstream ref}"
pre_ref="${3:?fork-before ref}"
post_ref="${4:?fork-after ref}"
src="${5:?fork checkout with the evaluator files}"
work="${6:?work directory}"
[ -n "${QBIT_JAY_GOROOT:-}" ] && export PATH="${QBIT_JAY_GOROOT}/bin:${PATH}"
export GOTOOLCHAIN=local
GOMODCACHE="$(go env GOMODCACHE)"; GOCACHE="$(go env GOCACHE)"
export GOMODCACHE GOCACHE
mkdir -p "${work}/out" "${work}/tmp"
work="$(cd "${work}" && pwd)"; export TMPDIR="${work}/tmp"
src="$(cd "${src}" && pwd)"

mk() { # name ref
	local d="${work}/$1"
	if [ ! -d "${d}/.git" ]; then
		git -c safe.directory='*' clone --quiet --no-hardlinks "${repo}" "${d}" || return 1
	fi
	git -c safe.directory='*' -C "${d}" checkout --quiet --detach "$2" || return 1
}
mk up "${up_ref}" && mk pre "${pre_ref}" && mk post "${post_ref}" || exit 1

copy() { # tree
	mkdir -p "$1/internal/qbit/eval/testdata"
	cp "${src}"/internal/qbit/eval/e4*.go "$1/internal/qbit/eval/" || return 1
	cp "${src}"/internal/qbit/eval/testdata/e4_heldout*.json "$1/internal/qbit/eval/testdata/" || return 1
}
rm -rf "${work}/up/internal/qbit"
copy "${work}/up" && copy "${work}/pre" && copy "${work}/post" || exit 1
sed -i 's#github.com/qbitdevz/qbit-jay/#github.com/Gentleman-Programming/engram/v3/#' "${work}"/up/internal/qbit/eval/e4*.go
if grep -rq 'github.com/qbitdevz/qbit-jay/' "${work}/up/internal/qbit/eval"; then echo "upstream adaptation incomplete" >&2; exit 1; fi

failed=0
sfx="${QBIT_JAY_E4_HELDOUT_BLOCK:+-b${QBIT_JAY_E4_HELDOUT_BLOCK}}"
runs=" ${QBIT_JAY_E4_HELDOUT_RUNS:-up pre post post-off} "
run() { # name tree dedupe
	local name="$1" tree="$2" mode="$3" iso rc commit
	commit="$(git -c safe.directory='*' -C "${work}/${tree}" rev-parse --short HEAD)"
	iso="$(mktemp -d "${work}/tmp/iso-XXXXXX")"
	mkdir -p "${iso}/home" "${iso}/data" "${iso}/pi"
	echo "run ${name}: tree ${tree} (${commit}), save dedupe '${mode:-default}'"
	(cd "${work}/${tree}" && env HOME="${iso}/home" USERPROFILE="${iso}/home" QBIT_JAY_DATA_DIR="${iso}/data" \
		ENGRAM_DATA_DIR="${iso}/data" PI_CODING_AGENT_DIR="${iso}/pi" QBIT_JAY_NO_IMPORT=1 \
		${mode:+QBIT_JAY_SAVE_DEDUPE=${mode}} QBIT_JAY_EVAL_LABEL="${name}" QBIT_JAY_EVAL_COMMIT="${commit}" \
		QBIT_JAY_E4_BACKGROUND="${QBIT_JAY_E4_BACKGROUND:-2000}" \
		${QBIT_JAY_E4_HELDOUT_FILE:+QBIT_JAY_E4_HELDOUT_FILE=${QBIT_JAY_E4_HELDOUT_FILE}} \
		QBIT_JAY_E4_HELDOUT_PAIRS="${work}/out/${name}${sfx}.json" \
		${QBIT_JAY_E4_HELDOUT_BLOCK:+QBIT_JAY_E4_HELDOUT_BLOCK=${QBIT_JAY_E4_HELDOUT_BLOCK}} \
		go test -tags eval -count=1 -timeout 30m ./internal/qbit/eval/ -run 'TestE4HeldoutPairs$' -v) >"${work}/out/${name}${sfx}.log" 2>&1
	rc=$?
	rm -rf "${iso}"
	echo "  exit ${rc} -> ${work}/out/${name}${sfx}.log"
	[ "${rc}" -ne 0 ] && failed=$((failed + 1))
}
case "${runs}" in *" up "*) run up up "" ;; esac
case "${runs}" in *" pre "*) run pre pre "" ;; esac
case "${runs}" in *" post "*) run post post auto ;; esac
case "${runs}" in *" post-def "*) run post-def post candidates ;; esac
case "${runs}" in *" post-off "*) run post-off post off ;; esac
[ "${failed}" -ne 0 ] && { echo "${failed} runs failed" >&2; exit 1; }
exit 0
