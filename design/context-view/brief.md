# Session context view: brief and task analysis

Feature: `odd/tasks/qbit-jay-m3-context-ranking.md`, T4 (S5 web): "Each injected memory carries a short reason (`rama`, `archivo modificado`, `reciente`), visible in the web UI."
The user asked, verbatim, for the reasons to be shown "en una interfaz web bonito, organizado, prolijo y de manera sencilla".
Design system: `design/system.md` (synced 2026-12-01 from `internal/qbit/theme/theme.go` and `internal/cloud/dashboard/static/styles.css`).

## Who and when

A developer who works with an agent (Claude Code, Pi, Codex) on a project that qbit-jay remembers. They open the dashboard when the agent surprised them: it remembered something stale, or missed something obvious. They want to see what qbit-jay will inject into the agent's context at session start for the current project, and why.

## The one job

Understand and trust what the agent will remember at session start. Trust comes from three answers: what is in there, in what order, and why each memory was picked.

## What they must see first

1. The memories in injection order, each with its reason label (`rama`, `archivo modificado`, `espejo ODD`, `consulta`, `subcarpeta`, `reciente`). This is the page's reason to exist.
2. Size against the budget: bytes used of the byte budget. S4 promises "same budget", so the bar answers "did the ranking cost me more context?".
3. Which signals were active (branch, modified files, subfolder, ODD mirrors, query) and how many memories each one pulled in.
4. Whether it fell back to recency because git failed (S6). This changes how to read every label on the page, so it is a notice above the list, not a footnote.

## Natural shape of the information

- A short ordered list (up to about 20 items, in practice 5 to 12). Order is meaningful: it is the order the agent reads. No pagination, no filtering, no search.
- Each item is small: a title, a meta line (type, numeric id, sync id) and one label. The label comes from a closed set of six values, so it fits a small pill.
- The signals are a short set of five facts about "right now" (a branch name, a file count, a folder, a mirror, a query). They explain the labels; they are not content.
- Input is three fields: project, working directory (the `cwd` of `GET /context`), optional query. One button.
- States: populated, empty (no memories), git failed (list still shows, all `reciente`), server error (nothing to show).

## Data from `GET /context?reasons=true&cwd=...&query=...`

Used as is: `context` (the agent text, shown on demand in direction 03), `items[]` with `id`, `sync_id`, `type`, `title`, `reason`. Counts per reason and the position (`#n`) are derived in the page from `items`.

## Gaps: data the page needs that the backend does not provide

| # | Gap | Why the page needs it | Placeholder in the artboards |
| --- | --- | --- | --- |
| G1 | Bytes used and byte budget | "Same budget" (S4) is only visible if both numbers are shown | `6,812 / 8,000 bytes` (invented figures) |
| G2 | Fallback flag, plus the failure reason (timeout, git missing) | The git-failed notice and the dimmed signals; today a fallback is indistinguishable from "no signal matched" | Notice "git status timed out after 50 ms" |
| G3 | Active signals with their values (branch and its tokens, modified file count and names, subfolder, mirrors found, query used) | The signals summary and the per-group explanation | Values written by hand from a plausible session |
| G4 | Empty versus "reasons not computed" | The response omits `items` when there are none or when no reasons were attached, so the page cannot tell "no memories" from "ranker returned nothing" | Empty state assumes no memories |
| G5 | Per-item bytes | Not required; would let the page show which memory is expensive. Not drawn | none |
| G6 | Where the signals are computed | The git signals run where the server process runs. A cloud dashboard cannot read a developer's `cwd`; the page only makes sense when the server runs on the developer's machine (or the page sends the git facts itself) | The working-directory field assumes a local server |
| G7 | Project list | The project selector needs the known projects; not part of `/context` | Two project names |
| G8 | Reason is one label per memory | A memory that matches both the branch and a modified file shows only the top reason; the page cannot show "also matched" | one label |

G1 to G3 are small additions to the `/context` response (for example a `report` object next to `items`). G6 is a product question for the user: where this page runs.

## Directions (differ in composition, share tokens and content)

1. **Ordered ledger**: one column. Summary card on top (count, bytes bar, signal chips with counts), then a plain numbered list with the label at the end of each row. Closest to what the agent reads.
2. **Grouped by reason**: one card per reason, each with its explanation (the branch name, the modified files) and its memories inside. Answers "why" before "what"; the `#n` position stays on each row.
3. **Signals rail and cards**: left rail with the budget and the signals (active or off), right side a grid of memory cards with the label on top. A button reveals the exact text the agent receives. Stacks to one column on narrow screens.

Every artboard has a state switcher at the top (design only, not part of the page): with memories, empty, git failed with recency fallback, server error. `#empty`, `#git` and `#server` in the URL open those states directly.

## Language

Page chrome is English, like the rest of the dashboard. The six reason labels are Spanish, exactly as the backend sends them (`ReasonBranch` and the others in `internal/store/context_ranker.go`).
