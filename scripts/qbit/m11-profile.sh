#!/usr/bin/env bash
# M11 (speed) profile: mem_save, mem_search and mem_context at the store level
# and through the MCP handler, fork against upstream Engram unchanged,
# interleaved on the same machine. Measures only; it changes no product code.
#
# Usage: scripts/qbit/m11-profile.sh <phase> <upstream-repo-or-url> <upstream-ref> <fork-checkout> <work-dir>
#
# Phases (run them in this order; each is idempotent):
#   setup    copy the fork (with its .git: use a clone, not a worktree; a copy without
#            it sends project detection down a path that runs git on every save and
#            inflates the fork) and a clone of upstream, adapt the eval
#            package for upstream, compile the eval test binaries
#   build    load the flat corpora (QBIT_JAY_EVAL_SIZES) once per tree
#   measure  QBIT_JAY_M11_ROUNDS rounds (default 3), fork then upstream each
#            round, TestM11Measure on a fresh copy of each database
#   rel      M3 relevance strategies (fork), optional scratch indexes (QBIT_JAY_M11_DDL)
#   prof     CPU and allocation profiles of the fork, per operation
#   trace    scratch copies with the SQL tracing shim: statements by time and
#            EXPLAIN QUERY PLAN (fork and upstream), and the M3 relevance
#            path (fork)
#   startup  release binaries: size, MCP and CLI startup against a 10k/100k
#            database copy, interleaved (QBIT_JAY_M11_STARTUP_TREES adds fork-pre)
#   setuppre the fork before M11 (QBIT_JAY_PRE_SRC, a checkout of that commit)
#            with the eval files of this one that it can compile, as tree fork-pre
#   digest   TestM11OutputDigest on QBIT_JAY_M11_TREES: hashes of search, context
#            and MCP outputs for a fixed workload, to compare builds byte for byte
#   e12      TestEval (E1, E2, E3) of QBIT_JAY_M11_TREES to <out>/e12-<tree>.json;
#            scripts/qbit/m11/diffe12.py compares two of them
#   stdio    scripts/qbit/e3latency through MCP stdio (QBIT_JAY_M11_STDIO_MEMORIES
#            saves, then searches and contexts) on QBIT_JAY_M11_TREES, interleaved
#
# Upstream does not contain the eval package, so a temporary clone receives a
# copy of it with the same two mechanical adaptations as eval-baseline.sh,
# minus the files that need fork-only code (the M3 ranker). The tracing shim
# (scripts/qbit/m11/store_sqltrace.go.txt) is copied into scratch trees only.
#
# Run it from the Linux filesystem (WSL: not under /mnt/c). Environment:
#   QBIT_JAY_GOROOT        Go toolchain root (default $HOME/sdk/go1.26.11)
#   QBIT_JAY_EVAL_SIZES    corpus sizes (default 10000,100000)
#   QBIT_JAY_M11_ROUNDS    rounds of the measure phase (default 3)
#   QBIT_JAY_M11_TREES     trees to measure (default "fork upstream")
#   QBIT_JAY_M11_TAG       label suffix and output prefix, for variants
#   QBIT_JAY_M11_ROUND_OFFSET  added to the round number (interleave variants by calling a phase once per round)
#   QBIT_JAY_M11_LOAD      "sessions": the E1-style database instead of the flat one (m11_test.go)
#   QBIT_JAY_M11_COMPACT   1: merge the FTS5 segments of each copy first (fork only; the state a
#                          long-running process reaches), then reopen it cold
#   QBIT_JAY_M11_ANALYZE, QBIT_JAY_M11_DDL, QBIT_JAY_M11_SAMPLES, QBIT_JAY_M11_REL
#                          passed through to the eval tests (see m11_test.go)
set -uo pipefail
export LC_ALL=C

phase="${1:?phase: setup|build|measure|rel|prof|trace|startup|setuppre|digest|e12|stdio}"
up_src="${2:?upstream repository path or URL}"
up_ref="${3:?upstream git ref}"
fork_src="${4:?fork checkout}"
work="${5:?work directory}"
go_root="${QBIT_JAY_GOROOT:-$HOME/sdk/go1.26.11}"
sizes="${QBIT_JAY_EVAL_SIZES:-10000,100000}"
rounds="${QBIT_JAY_M11_ROUNDS:-3}"
trees="${QBIT_JAY_M11_TREES:-fork upstream}"
tag="${QBIT_JAY_M11_TAG:-}"

export PATH="${go_root}/bin:${PATH}"
export GOTOOLCHAIN=local
mkdir -p "${work}"
work="$(cd "${work}" && pwd)"
out="${work}/out"
mkdir -p "${out}" "${work}/tmp" "${work}/bin" "${work}/db"
export TMPDIR="${work}/tmp" # databases and copies are written here: keep it off tmpfs
git_() { git -c safe.directory='*' "$@"; }

# Nothing a run starts may reach the user's real data: every test binary and
# every binary under test runs with a temporary home and data directory.
iso() {
	local h="${work}/iso-home"
	mkdir -p "${h}/pi" "${h}/data"
	env HOME="${h}" USERPROFILE="${h}" PI_CODING_AGENT_DIR="${h}/pi" QBIT_JAY_DATA_DIR="${h}/data" 		ENGRAM_DATA_DIR="${h}/data" QBIT_JAY_NO_IMPORT=1 "$@"
}

fork_commit="${QBIT_JAY_EVAL_COMMIT:-$(git_ -C "${fork_src}" rev-parse --short HEAD 2>/dev/null || echo unknown)}"

# Files of the eval package that need fork-only code.
# The M4.1 evaluators (m41_*.go) and the search expansion of load.go exist only in the fork.
fork_only=(e1rank.go e1rank_test.go e3rank.go m11rel_test.go m11compact_test.go m11fc_test.go m41_*.go m4_*.go m4t6_*.go)

adapt_upstream_eval() { # <tree-root>
	local root="$1"
	mkdir -p "${root}/internal/qbit"
	rm -rf "${root}/internal/qbit/eval"
	cp -r "${work}/fork/internal/qbit/eval" "${root}/internal/qbit/"
	for f in "${fork_only[@]}"; do rm -f "${root}"/internal/qbit/eval/${f}; done
	# load.go opens the store with the fork's search expansion: upstream has neither the package nor the fields.
	sed -i -e '/internal\/qbit\/env"/d' -e '/SearchExpand: store.ParseSearchExpandMode/d' \
		-e '/QBIT_JAY_EVAL_EXPAND_BELOW/,/^\t}$/d' -e '/^\t"strconv"$/d' "${root}/internal/qbit/eval/load.go"
	sed -i \
		-e 's#github.com/qbitdevz/qbit-jay/#github.com/Gentleman-Programming/engram/v3/#' \
		-e 's#store\.DatabaseFile#"engram.db"#' \
		"${root}"/internal/qbit/eval/*.go
	if grep -rq 'github.com/qbitdevz/qbit-jay/\|store\.DatabaseFile' "${root}/internal/qbit/eval"; then
		echo "upstream adaptation incomplete in ${root}" >&2
		exit 1
	fi
}

add_shim() { # <tree-root>
	local root="$1"
	cp "${fork_src}/scripts/qbit/m11/store_sqltrace.go.txt" "${root}/internal/store/m11_sqltrace.go"
	sed -i 's#return generationConn{Conn: conn, generation: d.generation}, nil#return generationConn{Conn: m11Wrap(conn), generation: d.generation}, nil#' \
		"${root}/internal/store/generation_fence.go"
	if ! grep -q 'm11Wrap(conn)' "${root}/internal/store/generation_fence.go"; then
		echo "tracing shim not applied in ${root}" >&2
		exit 1
	fi
}

tree_dir() {
	case "$1" in
	upstream) echo "${work}/upstream" ;;
	fork-pre) echo "${work}/fork-pre" ;;
	*) echo "${work}/fork" ;;
	esac
}
db_tree() { echo "${1%-pre}"; } # fork-pre measures the databases built by the fork
tree_commit() {
	case "$1" in
	upstream) git_ -C "${work}/upstream" rev-parse --short HEAD ;;
	fork-pre) echo "${QBIT_JAY_PRE_COMMIT:-pre-m11}" ;;
	*) echo "${fork_commit}" ;;
	esac
}
eval_bin() { echo "${work}/bin/$1${2:-}.eval.test"; }

case "${phase}" in
setup)
	if [ ! -d "${work}/upstream/.git" ]; then
		git_ clone --quiet --no-hardlinks "${up_src}" "${work}/upstream" || exit 1
	fi
	git_ -C "${work}/upstream" checkout --quiet --detach "${up_ref}" || exit 1
	git_ -C "${work}/upstream" checkout --quiet -- . || exit 1
	rm -rf "${work}/fork"
	mkdir -p "${work}/fork"
	(cd "${fork_src}" && tar -cf - .) | tar -xf - -C "${work}/fork" || exit 1
	adapt_upstream_eval "${work}/upstream"
	for tree in fork upstream; do
		(cd "$(tree_dir "${tree}")" && go vet -tags eval ./internal/qbit/eval/ && go test -c -tags eval -o "$(eval_bin "${tree}")" ./internal/qbit/eval/) || exit 1
	done
	echo "setup ok: fork ${fork_commit}, upstream $(tree_commit upstream)"
	;;

build)
	for tree in fork upstream; do
		mkdir -p "${work}/db/${tree}"
		echo "build ${tree}: sizes ${sizes}"
		(cd "$(tree_dir "${tree}")/internal/qbit/eval" && QBIT_JAY_M11_DB="${work}/db/${tree}" QBIT_JAY_EVAL_SIZES="${sizes}" \
			iso "$(eval_bin "${tree}")" -test.run '^TestM11Build$' -test.v -test.timeout 240m) >"${out}/build-${tree}.log" 2>&1
		rc=$?
		tail -3 "${out}/build-${tree}.log"
		[ "${rc}" -eq 0 ] || { echo "build ${tree} failed (${rc})" >&2; exit 1; }
	done
	;;

measure)
	n=0
	failed=0
	for r0 in $(seq "${rounds}"); do
		r=$((r0 + ${QBIT_JAY_M11_ROUND_OFFSET:-0}))
		for tree in ${trees}; do
			n=$((n + 1))
			label="${tree}${tag:+-${tag}}"
			echo "run ${n}: ${label} round ${r}, sizes ${sizes}"
			(cd "$(tree_dir "${tree}")/internal/qbit/eval" && QBIT_JAY_M11_DB="${work}/db/${tree}" QBIT_JAY_EVAL_SIZES="${sizes}" \
				QBIT_JAY_EVAL_LABEL="${label}" QBIT_JAY_EVAL_COMMIT="$(tree_commit "${tree}")" QBIT_JAY_M11_ROUND="${r}" \
				QBIT_JAY_M11_OUT="${out}/m11-${label}-r${r}.json" \
				iso "$(eval_bin "${tree}")" -test.run '^TestM11Measure$' -test.v -test.timeout 240m) >"${out}/m11-${label}-r${r}.log" 2>&1
			rc=$?
			echo "  exit ${rc}"
			[ "${rc}" -eq 0 ] || failed=$((failed + 1))
		done
	done
	[ "${failed}" -eq 0 ] || { echo "${failed} of ${n} runs failed; see ${out}" >&2; exit 1; }
	;;

rel)
	# M3 relevance candidate lookup (fork only): recency, relevance with no
	# signals, with injected git signals, with git signals and a query.
	# QBIT_JAY_M11_DDL adds scratch indexes to each copy (never committed).
	for r0 in $(seq "${rounds}"); do
		r=$((r0 + ${QBIT_JAY_M11_ROUND_OFFSET:-0}))
		label="fork${tag:+-${tag}}"
		(cd "$(tree_dir fork)/internal/qbit/eval" && QBIT_JAY_M11_DB="${work}/db/fork" QBIT_JAY_EVAL_SIZES="${sizes}" 			QBIT_JAY_EVAL_LABEL="${label}" QBIT_JAY_M11_OUT="${out}/m11-${label}-r${r}.json" 			iso "$(eval_bin fork)" -test.run '^TestM11Relevance$' -test.v -test.timeout 240m) >"${out}/m11-rel-${label}-r${r}.log" 2>&1
		echo "rel ${label} round ${r}: exit $?"
	done
	;;

prof)
	for tree in ${trees}; do
		label="${tree}${tag:+-${tag}}"
		mkdir -p "${work}/prof"
		(cd "$(tree_dir "${tree}")/internal/qbit/eval" && QBIT_JAY_M11_DB="${work}/db/${tree}" QBIT_JAY_EVAL_SIZES="${sizes}" \
			QBIT_JAY_EVAL_LABEL="${label}" QBIT_JAY_M11_PROF="${work}/prof" \
			iso "$(eval_bin "${tree}")" -test.run '^TestM11Measure$' -test.v -test.timeout 240m) >"${out}/m11-prof-${label}.log" 2>&1
		echo "prof ${label}: exit $? (profiles in ${work}/prof)"
	done
	;;

trace)
	for tree in ${trees}; do
		scratch="${work}/${tree}-trace"
		rm -rf "${scratch}"
		mkdir -p "${scratch}"
		(cd "$(tree_dir "${tree}")" && tar -cf - .) | tar -xf - -C "${scratch}" || exit 1
		add_shim "${scratch}"
		(cd "${scratch}" && go test -c -tags 'eval m11trace' -o "$(eval_bin "${tree}" -trace)" ./internal/qbit/eval/) || exit 1
		label="${tree}${tag:+-${tag}}"
		runs='^TestM11Trace$'
		[ "${tree}" = fork ] && runs='^(TestM11Trace|TestM11Relevance)$'
		(cd "${scratch}/internal/qbit/eval" && QBIT_JAY_M11_DB="${work}/db/${tree}" QBIT_JAY_EVAL_SIZES="${sizes}" \
			QBIT_JAY_EVAL_LABEL="${label}" QBIT_JAY_M11_OUT="${out}/m11-trace-${label}.json" \
			iso "$(eval_bin "${tree}" -trace)" -test.run "${runs}" -test.v -test.timeout 240m) >"${out}/m11-trace-${label}.log" 2>&1
		echo "trace ${label}: exit $? (${out}/m11-trace-${label}.log)"
	done
	;;

startup)
	# Release binaries, as the baseline builds them.
	st_trees="${QBIT_JAY_M11_STARTUP_TREES:-fork upstream}"
	for tree in ${st_trees}; do
		dir="$(tree_dir "${tree}")"
		cmd=cmd/qbit-jay
		[ "${tree}" = upstream ] && cmd=cmd/engram
		(cd "${dir}" && CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o "${work}/bin/${tree}-release" "./${cmd}") || exit 1
		ls -l "${work}/bin/${tree}-release" | awk '{print $5, $9}'
	done
	(cd "${work}/fork" && go build -o "${work}/bin/e3latency" ./scripts/qbit/e3latency) || exit 1
	n=0
	for r in $(seq "${rounds}"); do
		for tree in ${st_trees}; do
			prefix=QBIT_JAY
			[ "${tree}" = upstream ] && prefix=ENGRAM
			for size in ${sizes//,/ }; do
				n=$((n + 1))
				scratch="$(mktemp -d "${work}/tmp/startup-XXXXXX")"
				cp -r "${work}/db/$(db_tree "${tree}")/n${size}" "${scratch}/data" && rm -f "${scratch}/data/DONE"
				home="$(mktemp -d "${work}/tmp/home-XXXXXX")"
				mkdir -p "${home}/pi"
				HOME="${home}" USERPROFILE="${home}" PI_CODING_AGENT_DIR="${home}/pi" QBIT_JAY_DATA_DIR="${scratch}/data" \
					QBIT_JAY_NO_IMPORT=1 \
					"${work}/bin/e3latency" -bin "${work}/bin/${tree}-release" -env-prefix "${prefix}" -data-dir "${scratch}/data" \
					-memories 0 -searches 0 -contexts 0 -startups 30 -json "${out}/m11-startup-${tree}-n${size}-r${r}.json" >/dev/null 2>&1
				echo "startup ${tree} n=${size} round ${r}: exit $?"
				rm -rf "${scratch}" "${home}"
			done
		done
	done
	;;

setuppre)
	pre_src="${QBIT_JAY_PRE_SRC:?QBIT_JAY_PRE_SRC: checkout of the fork before M11}"
	rm -rf "${work}/fork-pre"
	mkdir -p "${work}/fork-pre"
	(cd "${pre_src}" && tar -cf - .) | tar -xf - -C "${work}/fork-pre" || exit 1
	# Eval files of this tree that compile against the old store: the output digest.
	cp "${work}/fork/internal/qbit/eval/m11digest_test.go" "${work}/fork-pre/internal/qbit/eval/" || exit 1
	(cd "${work}/fork-pre" && go vet -tags eval ./internal/qbit/eval/ && go test -c -tags eval -o "$(eval_bin fork-pre)" ./internal/qbit/eval/) || exit 1
	(cd "${work}/fork-pre" && CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o "${work}/bin/fork-pre-release" ./cmd/qbit-jay) || exit 1
	echo "setuppre ok: ${QBIT_JAY_PRE_COMMIT:-pre-m11}"
	;;

digest)
	for tree in ${QBIT_JAY_M11_TREES:-fork upstream}; do
		label="${tree}${tag:+-${tag}}"
		(cd "$(tree_dir "${tree}")/internal/qbit/eval" && QBIT_JAY_M11_DB="${work}/db/$(db_tree "${tree}")" QBIT_JAY_EVAL_SIZES="${sizes}" 			iso "$(eval_bin "${tree}")" -test.run '^TestM11OutputDigest$' -test.v -test.timeout 240m) >"${out}/digest-${label}.log" 2>&1
		echo "digest ${label}: exit $?"
		grep '^DIGEST' "${out}/digest-${label}.log"
	done
	;;

e12)
	for tree in ${QBIT_JAY_M11_TREES:-fork upstream}; do
		label="${tree}${tag:+-${tag}}"
		(cd "$(tree_dir "${tree}")/internal/qbit/eval" && QBIT_JAY_EVAL_LABEL="${label}" QBIT_JAY_EVAL_COMMIT="$(tree_commit "${tree}")" 			QBIT_JAY_EVAL_JSON="${out}/e12-${label}.json" QBIT_JAY_EVAL_SIZES="${QBIT_JAY_E12_SIZES:-1000,10000}" 			iso "$(eval_bin "${tree}")" -test.run '^TestEval$' -test.v -test.timeout 240m) >"${out}/e12-${label}.log" 2>&1
		echo "e12 ${label}: exit $?"
	done
	;;

stdio)
	for tree in fork upstream; do
		dir="$(tree_dir "${tree}")"
		cmd=cmd/qbit-jay
		[ "${tree}" = upstream ] && cmd=cmd/engram
		(cd "${dir}" && CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o "${work}/bin/${tree}-release" "./${cmd}") || exit 1
	done
	(cd "${work}/fork" && go build -o "${work}/bin/e3latency" ./scripts/qbit/e3latency) || exit 1
	for r in $(seq "${rounds}"); do
		for tree in ${QBIT_JAY_M11_TREES:-fork upstream}; do
			prefix=QBIT_JAY
			[ "${tree}" = upstream ] && prefix=ENGRAM
			home="$(mktemp -d "${work}/tmp/home-XXXXXX")"
			mkdir -p "${home}/pi"
			label="${tree}${tag:+-${tag}}"
			HOME="${home}" USERPROFILE="${home}" PI_CODING_AGENT_DIR="${home}/pi" QBIT_JAY_DATA_DIR="${home}/unused" QBIT_JAY_NO_IMPORT=1 				"${work}/bin/e3latency" -bin "${work}/bin/${tree}-release" -env-prefix "${prefix}" 				-memories "${QBIT_JAY_M11_STDIO_MEMORIES:-10000}" -startups 10 -json "${out}/stdio-${label}-r${r}.json" >"${out}/stdio-${label}-r${r}.log" 2>&1
			echo "stdio ${label} round ${r}: exit $?"
			rm -rf "${home}"
		done
	done
	;;

*)
	echo "unknown phase ${phase}" >&2
	exit 2
	;;
esac
