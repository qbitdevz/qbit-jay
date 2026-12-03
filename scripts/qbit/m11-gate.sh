#!/usr/bin/env bash
# M11 speed gate for mem_save (M9 T4): Engram, the fork with the twin candidates
# (QBIT_JAY_SAVE_DEDUPE=candidates, the product default until L14, now opt-in) and the fork with it off, interleaved round by
# round on the same machine, through the MCP handler, at the sizes of
# QBIT_JAY_EVAL_SIZES (default 10000), fork compacted as in the M11 sections.
# Measures only; it wraps m11-profile.sh, so run its `setup` and `build` phases
# first with the same <work-dir>, from a clone with its own .git (not a worktree).
#
# Usage: scripts/qbit/m11-gate.sh <upstream-repo> <upstream-ref> <fork-checkout> <work-dir>
# Then:  python3 -I scripts/qbit/m11/gate-stats.py <work-dir>/out
# Environment:
#   QBIT_JAY_GATE_ROUNDS   rounds (default 20); the order of the three variants
#                          rotates every round so no variant always runs first
#   QBIT_JAY_M11_SAMPLES   searches,contexts,saves,warmup (default 500,240,200,30,
#                          as in the M11 sections; mem_save is timed on half of the saves)
#   QBIT_JAY_GATE_FIRST    first round number (default 1), to resume
set -uo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
up_src="${1:?upstream repository}"
up_ref="${2:?upstream ref}"
fork_src="${3:?fork checkout}"
work="${4:?work directory}"
rounds="${QBIT_JAY_GATE_ROUNDS:-20}"
first="${QBIT_JAY_GATE_FIRST:-1}"
export QBIT_JAY_EVAL_SIZES="${QBIT_JAY_EVAL_SIZES:-10000}"
variants=(upstream fork-def fork-off)
run() { # variant round
	local v="$1" r="$2" tree tag mode compact
	case "${v}" in
	upstream) tree=upstream tag="" mode="" compact="" ;;
	fork-def) tree=fork tag=def mode=candidates compact=1 ;;
	fork-off) tree=fork tag=off mode=off compact=1 ;;
	esac
	env ${mode:+QBIT_JAY_SAVE_DEDUPE=${mode}} ${compact:+QBIT_JAY_M11_COMPACT=${compact}} \
		QBIT_JAY_M11_TREES="${tree}" QBIT_JAY_M11_TAG="${tag}" QBIT_JAY_M11_ROUNDS=1 QBIT_JAY_M11_ROUND_OFFSET=$((r - 1)) \
		bash "${here}/m11-profile.sh" measure "${up_src}" "${up_ref}" "${fork_src}" "${work}" >/dev/null 2>&1
	echo "round ${r} ${v}: exit $?"
}
for ((r = first; r < first + rounds; r++)); do
	for ((i = 0; i < 3; i++)); do
		run "${variants[$(((i + r - 1) % 3))]}" "${r}"
	done
done
