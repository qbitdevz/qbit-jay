#!/usr/bin/env bash
# M4 T6 (S10) gates: mem_search and mem_save p95 at 10,000 memories through the
# MCP handler, Engram (upstream) against the fork with the semantic mode off and
# with it on (QBIT_JAY_SEMANTIC=auto, model installed, every vector built, the
# background worker running), interleaved round by round on the same machine,
# 20 rounds, the order of the three variants rotating. Measures only; it wraps
# m11-profile.sh (setup and build phases, the same databases) and runs its eval
# binaries directly for the auto variant, whose database lives under
# <work-dir>/sem.
#
# Usage: scripts/qbit/m4-gate.sh <phase> <upstream-repo> <upstream-ref> <fork-checkout> <work-dir>
#   phases (in this order; the first two are m11-profile.sh's):
#     setup, build   as in m11-profile.sh (fork checkout = a clone with its own .git)
#     embed          the product's worker embeds a copy of the fork database (backfill time, RSS)
#     gate           QBIT_JAY_GATE_ROUNDS rounds (default 20), QBIT_JAY_GATE_FIRST to resume
#     diag           QBIT_JAY_DIAG_ROUNDS (default 8) extra rounds numbered from 101: fork-off, fork-semdb-off
#                    (the mode off on the database that holds the vectors) and fork-auto, to tell what the
#                    vectors in the database cost from what the semantic mode costs
#     recall         TestM4T6Recall: E2 and the held-out sets, off against auto, on the product path
#   then: python3 -I scripts/qbit/m11/m4-gate-stats.py <work-dir>/out
# Environment:
#   QBIT_JAY_SEMANTIC_DIR  the installed model: <data dir>/semantic after `qbit-jay semantic install` (required)
#   QBIT_JAY_M11_SAMPLES   as in m11-gate.sh (default 500,240,200,30)
set -uo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
phase="${1:?phase: setup|build|embed|gate|recall}"
up_src="${2:?upstream repository}"
up_ref="${3:?upstream ref}"
fork_src="${4:?fork checkout}"
work="${5:?work directory}"
rounds="${QBIT_JAY_GATE_ROUNDS:-20}"
first="${QBIT_JAY_GATE_FIRST:-1}"
export QBIT_JAY_EVAL_SIZES="${QBIT_JAY_EVAL_SIZES:-10000}"
export PATH="${QBIT_JAY_GOROOT:-$HOME/sdk/go1.26.11}/bin:${PATH}"
export GOTOOLCHAIN=local
mkdir -p "${work}"
work="$(cd "${work}" && pwd)"
out="${work}/out"
mkdir -p "${out}" "${work}/tmp" "${work}/sem"
export TMPDIR="${work}/tmp"
eval_bin() { echo "${work}/bin/$1.eval.test"; }

# Nothing a run starts may reach the user's real data.
iso() {
	local h="${work}/iso-home"
	mkdir -p "${h}/pi" "${h}/data"
	env HOME="${h}" USERPROFILE="${h}" PI_CODING_AGENT_DIR="${h}/pi" QBIT_JAY_DATA_DIR="${h}/data" \
		ENGRAM_DATA_DIR="${h}/data" QBIT_JAY_NO_IMPORT=1 "$@"
}

need_model() {
	[ -n "${QBIT_JAY_SEMANTIC_DIR:-}" ] && [ -f "${QBIT_JAY_SEMANTIC_DIR}/model.safetensors" ] || {
		echo "set QBIT_JAY_SEMANTIC_DIR to the installed model directory (qbit-jay semantic install)" >&2
		exit 2
	}
}

case "${phase}" in
setup | build)
	exec bash "${here}/m11-profile.sh" "${phase}" "${up_src}" "${up_ref}" "${fork_src}" "${work}"
	;;
embed)
	need_model
	(cd "${work}/fork/internal/qbit/eval" && QBIT_JAY_M11_DB="${work}/db/fork" QBIT_JAY_M4T6_SEM="${work}/sem" \
		iso "$(eval_bin fork)" -test.run '^TestM4T6Embed$' -test.v -test.count=1 -test.timeout 60m) >"${out}/embed.log" 2>&1
	rc=$?
	grep -E '^n=|^---|FAIL|ok' "${out}/embed.log" | tail -5
	exit "${rc}"
	;;
recall)
	need_model
	(cd "${work}/fork/internal/qbit/eval" && QBIT_JAY_M11_DB="${work}/db/fork" QBIT_JAY_M4T6_SEM="${work}/sem" \
		iso "$(eval_bin fork)" -test.run '^TestM4T6Recall$' -test.v -test.count=1 -test.timeout 60m) >"${out}/recall.log" 2>&1
	echo "recall: exit $? (${out}/recall.log)"
	;;
gate | diag)
	need_model
	variants=(upstream fork-off fork-auto)
	run() { # variant round
		local v="$1" r="$2" tree db compact semantic
		case "${v}" in
		upstream) tree=upstream db="${work}/db/upstream" compact="" semantic="" ;;
		fork-off) tree=fork db="${work}/db/fork" compact=1 semantic="" ;;
		fork-auto) tree=fork db="${work}/sem" compact=1 semantic=auto ;;
		fork-semdb-off) tree=fork db="${work}/sem" compact=1 semantic="" ;;
		esac
		dir="${work}/${tree}"
		(cd "${dir}/internal/qbit/eval" && env ${compact:+QBIT_JAY_M11_COMPACT=${compact}} ${semantic:+QBIT_JAY_SEMANTIC=auto QBIT_JAY_SEMANTIC_DIR=${QBIT_JAY_SEMANTIC_DIR}} \
			QBIT_JAY_M11_DB="${db}" QBIT_JAY_EVAL_SIZES="${QBIT_JAY_EVAL_SIZES}" QBIT_JAY_EVAL_LABEL="${v}" \
			QBIT_JAY_M11_ROUND="${r}" QBIT_JAY_M11_OUT="${out}/m11-${v}-r${r}.json" \
			bash -c 'exec "$@"' _ env HOME="${work}/iso-home" USERPROFILE="${work}/iso-home" PI_CODING_AGENT_DIR="${work}/iso-home/pi" \
			QBIT_JAY_DATA_DIR="${work}/iso-home/data" ENGRAM_DATA_DIR="${work}/iso-home/data" QBIT_JAY_NO_IMPORT=1 \
			"$(eval_bin "${tree}")" -test.run '^TestM11Measure$' -test.v -test.count=1 -test.timeout 60m) >"${out}/m11-${v}-r${r}.log" 2>&1
		echo "round ${r} ${v}: exit $?"
	}
	mkdir -p "${work}/iso-home/pi" "${work}/iso-home/data"
	if [ "${phase}" = diag ]; then
		variants=(fork-off fork-semdb-off fork-auto)
		first=101
		rounds="${QBIT_JAY_DIAG_ROUNDS:-8}"
	fi
	for ((r = first; r < first + rounds; r++)); do
		for ((i = 0; i < 3; i++)); do
			run "${variants[$(((i + r - 1) % 3))]}" "${r}"
		done
	done
	;;
*)
	echo "unknown phase ${phase}" >&2
	exit 2
	;;
esac
