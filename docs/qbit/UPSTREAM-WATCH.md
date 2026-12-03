# Upstream watch

qbit-jay is independent of Engram (spec section 5, decision of 2026-12-03). It does not sync with Engram. Once a month someone reads what changed upstream and ports, by hand, only the security fixes and bug fixes that apply to qbit-jay.

Last reviewed upstream commit: `11521f4f3776db6d94dc17c11731bad35b71c7bc`
Last review date: 2026-12-03 (starting commit, nothing reviewed since)

## Monthly procedure

1. Run `scripts/upstream-watch.sh` (POSIX sh, read-only). It fetches `https://github.com/Gentleman-Programming/engram` `main` into `FETCH_HEAD` with `--no-tags`, never merges, and prints the upstream commits since the commit recorded above. Subjects with fix, security, CVE or bug are listed first as candidates. It needs network access and creates no branch, tag or remote.
2. For each candidate (and any other commit that looks relevant), read the upstream commit and decide:
   - **Applies:** the code it fixes exists in qbit-jay (check by file and behaviour, since paths and identifiers differ: module path, `cmd/qbit-jay`, `QBIT_JAY_*`).
   - **Does not apply:** the code was removed or changed, or the fix is for something qbit-jay does not ship. Note it in the table below.
3. Port a fix that applies by hand, in a normal pull request to qbit-jay. The PR description cites the upstream commit (`Gentleman-Programming/engram@<sha>` and its PR or issue). Add or adapt a test that fails without the fix. Do not merge or cherry-pick upstream branches wholesale. Ported Go code still imports `github.com/Gentleman-Programming/engram/v3`: run `scripts/qbit/rewrite-module-path.sh`, then regenerate templ and run `go mod tidy` if the port needs it.
4. Never change the compatibility guarantees (spec 6.1) while porting: Engram database import, MCP tool names, input schemas and documented behaviour (changes only additive or versioned), licence and attribution.
5. Update the two lines at the top of this file in the review pull request (or its own docs commit): the last reviewed commit, which is the upstream head the script printed, and the date. Add one row to the log below.

Feature work in upstream (new tools, schema changes) is not ported by default. If something looks worth having, raise it with the project owner as a normal requirement.

## Review log

| Date | Reviewed up to | Ported (qbit-jay PR, upstream commit) | Not applicable or skipped |
| --- | --- | --- | --- |
| 2026-12-03 | `11521f4` | none | Starting point of qbit-jay |
