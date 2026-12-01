# qbit-jay design system

Synced 2026-12-01 for `odd/tasks/qbit-jay-m3-context-ranking.md` (T4). Read-only sources:

- `internal/qbit/theme/theme.go` and `internal/qbit/theme/css.go` (generate the `--qj-*` custom properties served at `/dashboard/static/theme.css`)
- `internal/cloud/dashboard/static/styles.css` (derived `--app-*` aliases, component rules)
- `docs/BRAND.md`, `assets/branding/` (identity, mascot, isotype, clear space)

The qbit-jay rebrand replaced the previous source (the `qbitdev-brand` token files, now only the ancestry of these values). `internal/qbit/theme` is the single source: the dashboard reads the same Go values as CSS custom properties, so this file records the `--qj-*` names. The qbitdev `--qb-*` and the `--jay-*` additions map into them (the mapping is in `theme.go`, field `Source`).

Dark is the default theme; light follows `prefers-color-scheme` and can be forced with `data-theme` on the root element. Both are listed. Artboards use system font stacks only (gentle-design hard rule); each artboard's tradeoff note names the real fonts.

## Colors, dark (default)

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--qj-bg` | `#04070D` | Page background; the only ground for glow | `internal/qbit/theme/theme.go` |
| `--qj-panel` | `#0B121B` | Cards, panels, tiles | `internal/qbit/theme/theme.go` |
| `--qj-line` | `#16222F` | Borders, dim lines | `internal/qbit/theme/theme.go` |
| `--qj-ink` | `#E8F2FF` | Text | `internal/qbit/theme/theme.go` |
| `--qj-muted` | `#8DA2B8` | Secondary text | `internal/qbit/theme/theme.go` |
| `--qj-blue` | `#2D7FFF` | Gradient start, emphasis | `internal/qbit/theme/theme.go` |
| `--qj-cyan` | `#35E0FF` | Glow, rim light, active state | `internal/qbit/theme/theme.go` |
| `--qj-green` | `#3DFF8B` | Gradient end | `internal/qbit/theme/theme.go` |
| `--qj-teal` | `#1FB6C9` | Secondary accent | `internal/qbit/theme/theme.go` |
| `--qj-sky` | `#5B9BFF` | Identifiers and links on dark | `internal/qbit/theme/theme.go` |
| `--qj-accent-text` | `#35E0FF` | Accent text, links, focus | `internal/qbit/theme/theme.go` |
| `--qj-on-accent` | `#04070D` | Text on a filled accent | `internal/qbit/theme/theme.go` |
| `--qj-success` | `#3DFF8B` | Success state | `internal/qbit/theme/theme.go` |
| `--qj-warn` | `#D9923A` | Warning state (acorn) | `internal/qbit/theme/theme.go` |
| `--qj-error` | `#FF6B7A` | Error state | `internal/qbit/theme/theme.go` |

## Colors, light

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--qj-bg` | `#F4F8FC` | Page background | `internal/qbit/theme/theme.go` |
| `--qj-panel` | `#FFFFFF` | Cards, panels | `internal/qbit/theme/theme.go` |
| `--qj-line` | `#D6E0EA` | Borders | `internal/qbit/theme/theme.go` |
| `--qj-ink` | `#0B1521` | Text | `internal/qbit/theme/theme.go` |
| `--qj-muted` | `#4F6275` | Secondary text | `internal/qbit/theme/theme.go` |
| `--qj-blue` | `#1F6FEB` | Emphasis (4.3:1 on `--qj-bg`: large text and lines only) | `internal/qbit/theme/theme.go` |
| `--qj-cyan` | `#0FA6C7` | Lines only (2.7:1) | `internal/qbit/theme/theme.go` |
| `--qj-green` | `#17B36A` | Lines only (2.7:1) | `internal/qbit/theme/theme.go` |
| `--qj-teal` | `#0FA6C7` | Lines only | `internal/qbit/theme/theme.go` |
| `--qj-sky` | `#1F6FEB` | Identifiers and links | `internal/qbit/theme/theme.go` |
| `--qj-accent-text` | `#1A5FCF` | Accent text; passes AA on both light surfaces | `internal/qbit/theme/theme.go` |
| `--qj-on-accent` | `#FFFFFF` | Text on a filled accent | `internal/qbit/theme/theme.go` |
| `--qj-success` | `#0B7A45` | Success text (darker green) | `internal/qbit/theme/theme.go` |
| `--qj-warn` | `#8A5427` | Warning text (acorn cap) | `internal/qbit/theme/theme.go` |
| `--qj-error` | `#B3261E` | Error text | `internal/qbit/theme/theme.go` |

## Colors, both themes (jay additions)

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--qj-white` | `#FFFFFF` | Pure white | `internal/qbit/theme/theme.go` |
| `--qj-jay-blue` | `#2F6FDB` | Mascot crest and back; graphics only on dark (4.2:1) | `internal/qbit/theme/theme.go` |
| `--qj-jay-blue-deep` | `#1B459E` | Mascot flight feathers; decorative | `internal/qbit/theme/theme.go` |
| `--qj-jay-blue-sky` | `#5B9BFF` | Mascot highlight facets | `internal/qbit/theme/theme.go` |
| `--qj-jay-mask` | `#070B12` | Mascot eye line | `internal/qbit/theme/theme.go` |
| `--qj-jay-beak` | `#1C2633` | Mascot beak | `internal/qbit/theme/theme.go` |
| `--qj-jay-beak-hi` | `#3A4A5E` | Mascot beak highlight | `internal/qbit/theme/theme.go` |
| `--qj-jay-face` | `#F2F7FD` | Mascot face | `internal/qbit/theme/theme.go` |
| `--qj-jay-belly` | `#B8C5D6` | Mascot belly | `internal/qbit/theme/theme.go` |
| `--qj-jay-acorn` | `#D9923A` | The acorn, memory motif | `internal/qbit/theme/theme.go` |
| `--qj-jay-acorn-cap` | `#8A5427` | Acorn cap | `internal/qbit/theme/theme.go` |
| `--qj-jay-bark` | `#5B3A1E` | Branch | `internal/qbit/theme/theme.go` |

## Derived aliases (dashboard)

Mixed from the tokens above so they follow both themes. Percentages are the mix share.

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--app-raised` | `color-mix(in srgb, var(--qj-panel), var(--qj-blue) 7%)` | Raised surfaces, badge fill | `internal/cloud/dashboard/static/styles.css` |
| `--app-surface` | `color-mix(in srgb, var(--qj-panel) 78%, transparent)` | Cards and data frames | `internal/cloud/dashboard/static/styles.css` |
| `--app-border` | `color-mix(in srgb, var(--qj-ink) 14%, transparent)` | Default border | `internal/cloud/dashboard/static/styles.css` |
| `--app-border-soft` | `color-mix(in srgb, var(--qj-ink) 8%, transparent)` | Row dividers | `internal/cloud/dashboard/static/styles.css` |
| `--app-shell-bg` | `color-mix(in srgb, var(--qj-bg) 94%, var(--qj-panel))` | App shell background | `internal/cloud/dashboard/static/styles.css` |
| `--app-tint-accent` | `color-mix(in srgb, var(--qj-accent-text) 12%, transparent)` | Accent tint | `internal/cloud/dashboard/static/styles.css` |
| `--app-tint-success` | `color-mix(in srgb, var(--qj-success) 12%, transparent)` | Success tint | `internal/cloud/dashboard/static/styles.css` |
| `--app-tint-warn` | `color-mix(in srgb, var(--qj-warn) 12%, transparent)` | Warning tint | `internal/cloud/dashboard/static/styles.css` |
| `--app-tint-error` | `color-mix(in srgb, var(--qj-error) 10%, transparent)` | Error tint | `internal/cloud/dashboard/static/styles.css` |
| `--app-edge-accent` | `color-mix(in srgb, var(--qj-accent-text) 50%, transparent)` | Accent border | `internal/cloud/dashboard/static/styles.css` |
| `--app-edge-success` | `color-mix(in srgb, var(--qj-success) 45%, transparent)` | Success border | `internal/cloud/dashboard/static/styles.css` |
| `--app-edge-warn` | `color-mix(in srgb, var(--qj-warn) 45%, transparent)` | Warning border | `internal/cloud/dashboard/static/styles.css` |
| `--app-edge-error` | `color-mix(in srgb, var(--qj-error) 50%, transparent)` | Error border | `internal/cloud/dashboard/static/styles.css` |

## Gradient and glow

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--qj-gradient` | `linear-gradient(135deg, #2D7FFF 0%, #35E0FF 50%, #3DFF8B 100%)` | Dark: primary button only. Light: flat `#1F6FEB` | `internal/qbit/theme/theme.go` |
| `--qj-glow-soft` | `0 0 24px rgba(53, 224, 255, 0.33)` | Dark only; button hover. Light: `none` | `internal/qbit/theme/theme.go` |
| `--qj-glow-strong` | `0 0 18px #35E0FF, 0 0 48px rgba(53, 224, 255, 0.4)` | Dark only; the one strong glow per screen (the isotype). Light: `none` | `internal/qbit/theme/theme.go` |

## Typography

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--qj-font-display` | `"Outfit", system-ui, sans-serif` | Wordmark and headlines, weight 500 to 700 | `internal/qbit/theme/theme.go` |
| `--qj-font-body` | `"Inter", system-ui, sans-serif` | Body text and buttons, weight 400 to 600 | `internal/qbit/theme/theme.go` |
| `--qj-font-mono` | `"JetBrains Mono", ui-monospace, monospace` | Labels, ids, code, table cells after the first (tabular numbers) | `internal/qbit/theme/theme.go` |

The dashboard ships the woff2 files in `internal/cloud/dashboard/static/fonts/` (SIL OFL 1.1). Artboard stand-ins (qbit-jay additions, never dashboard tokens):

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--jay-font-display` | `system-ui, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif` | Artboard stand-in for Outfit | gentle-design system-font rule |
| `--jay-font-body` | `system-ui, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif` | Artboard stand-in for Inter | gentle-design system-font rule |
| `--jay-font-mono` | `ui-monospace, "Cascadia Code", Consolas, monospace` | Artboard stand-in for JetBrains Mono | gentle-design system-font rule |

Sizes in use (`styles.css`): badge 0.74rem; alert 0.9rem; button 0.9rem weight 600; footer 0.72rem.

## Spacing

A 4 px scale, a qbit-jay decision recorded in `theme.go`.

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--qj-space-1` | `4px` | Tight gaps | `internal/qbit/theme/theme.go` |
| `--qj-space-2` | `8px` | Inline gaps | `internal/qbit/theme/theme.go` |
| `--qj-space-3` | `12px` | Control padding | `internal/qbit/theme/theme.go` |
| `--qj-space-4` | `16px` | Card padding | `internal/qbit/theme/theme.go` |
| `--qj-space-5` | `24px` | Section gap | `internal/qbit/theme/theme.go` |
| `--qj-space-6` | `32px` | Large gap | `internal/qbit/theme/theme.go` |
| `--qj-space-7` | `48px` | Page rhythm | `internal/qbit/theme/theme.go` |

## Radius

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--qj-radius-field` | `12px` | Inputs, buttons, alerts, shell | `internal/qbit/theme/theme.go` |
| `--qj-radius-card` | `20px` | Cards and panels | `internal/qbit/theme/theme.go` |
| `--qj-radius-pill` | `999px` | Badges, pills | `internal/qbit/theme/theme.go` |

## Motion

| Token | Value | Usage | Source |
| --- | --- | --- | --- |
| `--qj-ease-standard` | `cubic-bezier(0.2, 0.8, 0.2, 1)` | Default transitions (button hover, 140 ms) | `internal/qbit/theme/theme.go` |
| `--qj-ease-enter` | `cubic-bezier(0, 0, 0.2, 1)` | Entrances | `internal/qbit/theme/theme.go` |
| `--qj-ease-exit` | `cubic-bezier(0.4, 0, 1, 1)` | Exits | `internal/qbit/theme/theme.go` |
| `--qj-ease-sine` | `cubic-bezier(0.45, 0, 0.55, 1)` | Breathing glow loop | `internal/qbit/theme/theme.go` |

## Shadows

Only the two glows above exist; surfaces use `box-shadow: none`. Light mode has no glow.

## Contrast (WCAG AA)

Computed from the values above. Text needs 4.5:1, graphics and large text 3:1.

| Pair | Ratio | Verdict |
| --- | --- | --- |
| `--qj-ink` on `--qj-bg`, dark | 17.8:1 | Pass |
| `--qj-muted` on `--qj-bg` / `--qj-panel`, dark | 7.7:1 / 7.2:1 | Pass |
| `--qj-accent-text` on `--qj-bg`, dark | 12.7:1 | Pass |
| `--qj-warn`, `--qj-error` on `--qj-bg`, dark | 7.8:1, 7.3:1 | Pass |
| `--qj-ink` on `--qj-bg`, light | 17.2:1 | Pass |
| `--qj-muted` on `--qj-bg`, light | 5.9:1 | Pass |
| `--qj-accent-text` on `--qj-panel` / `--qj-bg`, light | 5.9:1 / 5.5:1 | Pass |
| `--qj-success`, `--qj-warn`, `--qj-error` on `--qj-panel`, light | 5.4:1, 6.2:1, 6.5:1 | Pass |
| `--qj-blue` on `--qj-bg`, light | 4.3:1 | Fails for body text |
| `--qj-cyan`, `--qj-green` on light | 2.7:1 | Lines only |

## Component rules

From `styles.css` and `docs/BRAND.md`:

- App shell: max width 1240 px, `--qj-radius-field`, 1 px `--app-border`, background `--app-shell-bg`. Header, tab navigation, main (gap 1.5rem), footer.
- Card, data frame, empty state: 1 px `--app-border`, `--qj-radius-card`, background `--app-surface`, no shadow. Padding `clamp(1rem, 2vw, 1.4rem)`.
- Badge: pill radius, 1 px border, 0.74rem, `--app-raised` fill, `--qj-ink` text. Variants `badge-success`, `badge-warning`, `badge-danger` (tint fill, edge border, state text) and `badge-muted` (`--qj-panel` fill, `--qj-muted` text).
- Alert: `--qj-radius-field`, padding 0.8rem 1.1rem, 0.9rem; `alert-danger` and `alert-success` use tint, edge and state text.
- Primary button: `--qj-gradient` fill, `--qj-on-accent` text, weight 600, hover adds `--qj-glow-soft`. Secondary: transparent, `--app-border`, ink text, accent border on hover.
- Table cells after the first column use the mono font with tabular numbers.
- Brand rules: one strong glow per screen (the isotype, dark only); the gradient on the primary action only; cyan and green never carry text in light mode; wordmark `qbit-jay` lowercase, one word, tagline `by qbitdev`.
- Isotype minimum 32 px, clear space half its height. The acorn is the memory motif. No Engram logos or imagery.
- Motion: glow breathing only, stopped by `prefers-reduced-motion`; `prefers-contrast: more` raises border opacity.
