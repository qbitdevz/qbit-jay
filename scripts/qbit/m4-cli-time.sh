#!/usr/bin/env bash
# M4 T6 (S10): wall time of a one-shot `qbit-jay search` on the embedded
# 10,000-memory database, semantic off against auto (scoped and --all), the
# state every CLI call starts from. Measures only. Run it from WSL/Linux.
#
# Usage: scripts/qbit/m4-cli-time.sh <qbit-jay binary> <embedded db dir (n10000 of m4-gate.sh embed)> <model dir> <work dir> [reps]
#   <model dir> is <data dir>/semantic/potion-multilingual-128M; its parent's
#   parent becomes the data directory of the auto runs, next to a copy of the database.
#
# What it prints: median, min and max of `reps` runs per configuration (default
# 20, after one untimed run so the files are in the page cache), interleaved
# round by round. A cold start (the 512 MB table not in the page cache) is not
# measured here: dropping the cache needs root. QBIT_JAY_CLI_QUERY picks the query: the
# model is loaded only when the lexical search leaves free slots (fewer results than the limit).
set -uo pipefail
bin="${1:?qbit-jay binary}"
db="${2:?embedded database directory}"
model="${3:?model directory}"
work="${4:?work directory}"
reps="${5:-20}"
mkdir -p "${work}"
work="$(cd "${work}" && pwd)"
data="${work}/cli-data"
home="${work}/cli-home"
rm -rf "${data}" "${home}"
mkdir -p "${data}" "${home}/pi"
cp "${db}"/* "${data}/" && rm -f "${data}/DONE"
mkdir -p "${data}/semantic"
ln -s "${model}" "${data}/semantic/$(basename "${model}")"

now() { date +%s%N; }
: >"${work}/cli-times.txt"
q="${QBIT_JAY_CLI_QUERY:-configuracion de la base de datos}"
exec1() { # label mode scope
	local label="$1" mode="$2" scope="$3" t0 t1
	t0=$(now)
	env HOME="${home}" USERPROFILE="${home}" PI_CODING_AGENT_DIR="${home}/pi" QBIT_JAY_DATA_DIR="${data}" \
		ENGRAM_DATA_DIR="${data}" QBIT_JAY_NO_IMPORT=1 QBIT_JAY_SEMANTIC="${mode}" \
		"${bin}" search "${q}" ${scope} >"${work}/cli-last.out" 2>"${work}/cli-last.err"
	t1=$(now)
	echo "${label} $(((t1 - t0) / 1000))" >>"${work}/cli-times.txt"
}
for c in "off-scoped off --project=web-shop" "auto-scoped auto --project=web-shop" "off-all off --all" "auto-all auto --all"; do
	set -- ${c}
	exec1 warmup "$2" "${3/=/ }"
done
: >"${work}/cli-times.txt"
for ((r = 0; r < reps; r++)); do
	for c in "off-scoped off --project=web-shop" "auto-scoped auto --project=web-shop" "off-all off --all" "auto-all auto --all"; do
		set -- ${c}
		exec1 "$1" "$2" "${3/=/ }"
	done
done
python3 -I - "${work}/cli-times.txt" <<'EOF'
import statistics, sys
t = {}
for line in open(sys.argv[1]):
    k, v = line.split()
    t.setdefault(k, []).append(int(v) / 1000)
for k, xs in t.items():
    print("%-12s median %.1f ms, min %.1f, max %.1f (n=%d)" % (k, statistics.median(xs), min(xs), max(xs), len(xs)))
EOF
echo "last output of the auto run, first line: $(head -c 100 "${work}/cli-last.out" | head -1)"
echo "last stderr: $(head -c 200 "${work}/cli-last.err")"
