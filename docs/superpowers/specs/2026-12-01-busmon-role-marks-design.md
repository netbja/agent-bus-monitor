# busmon role marks: one sober mark per role

- Status: r1, spec only, for review (subject `role-marks-spec`). Not built. It is one build step,
  independent of plan-lifecycle step 6.
- Date: 2026-12-01. Author: architect. Base: origin/dev `a55bfec1`.
- Source: the person's directive of 2026-12-01, §10
  (`agent-bus-monitor-doc/directive-archi-plan-lisibilite.md`), relayed by master as task
  `role-marks-spec` (cmd 1796131848296-0). The person's words: "no space-invader symbols, simple
  and professional agent icons".
- The colour rule is plan-lifecycle r6 §B2.1 (spec `plan-readability-spec`): accent, OK, dim and
  plain text. This spec applies it to agents.

## 1. Today

- `display.icons` (`config/keys.go:141`, default `off`: `off | nerd | agent-font`) draws a
  **maker's** icon, keyed by client and provider (`cmd/busmon/theme.go:461-505`, `agentIcon`,
  `iconPair`):
  - with `agent-font` (Herdr Agent Icons), it is the maker's logo. Claude Code's is the pixel
    creature, a likely "space invader";
  - with `nerd`, it is a lettered box per provider. That is this host's setting
    (`~/.config/agentbus/config.toml`: `icons = "nerd"`, read on 2026-12-01).

  It is drawn in the Agents panel (`agents.go:558`), Tokens, account cards and settings. The
  header's icon (`header.go:184`) is a **provider's**, beside its quota gauge: it names no agent,
  so this spec leaves it alone.
- The Work view's TEAM rows (`work_view.go:178`, `work_kanban.go:119`) draw `●` in `RoleOK` when
  the agent is working, and `○` muted otherwise: a state dot, which says nothing about the role.
- The Agents panel draws a state glyph per presence (`agents.go:270`, parked `GlyphIdle` muted,
  and so on), then the optional maker's icon, then the name and a state word.
- Nothing says the **role** at a glance.
- busmon's no-colour theme (`theme.go:157`) maps every role to the default colour and draws no
  faint attribute. So under `NO_COLOR`, dim is not visible.

## 2. The marks

One mark, one cell, before the agent's name. It is keyed by the agent's name, looked up in a
fixed table in busmon, and never read from bus text. The table is `roleMarks` in
`cmd/busmon/rolemarks.go`.

| Agents (roles.toml) | `shapes` (default) | `nerd` | `letters` |
|---|---|---|---|
| master | `◆` | `nf-md-robot` U+F06A9 | `[M]` |
| architect | `◇` | `nf-md-floor_plan` U+F0821 | `[A]` |
| coder, coder2, ui-grok, ui-kimi | `●` | `nf-md-code_braces` U+F0169 | `[C]`, `[C2]`, `[UG]`, `[UK]` |
| foureyes, reviewer-codex, security | `◎` | `nf-md-eye` U+F0208 | `[R1]`, `[R2]`, `[SE]` |
| sentinel, deploy, docs, infra | `▪` | `nf-md-cog` U+F0493 | `[SN]`, `[DP]`, `[DC]`, `[IN]` |
| a name not in the table (a person's custom role) | `▪` | `nf-md-cog` | its first two letters, upper case; a digit appended if that is taken |

- **The Nerd Font code points** are from Nerd Fonts v3.4.0's `glyphnames.json` (2025-04-24):
  `md-robot` f06a9, `md-floor_plan` f0821, `md-code_braces` f0169, `md-eye` f0208, `md-cog`
  f0493. They are Material Design (`nf-md-*`), as lazygit and k9s use. The five go into
  `IconGlyphs`' closed set (`theme.go:483`), beside `nfAlpha*`. A nerd mark is drawn as an
  `iconPair`: the rune, then the blank cell busmon writes, as for the makers' icons.
- The number is already in the name (`coder2`), so a shape says only the role.
- **Letters are padded to 4 cells**, so names stay aligned.
- **Parked** (`bus.PresenceParked`): `◌`, dim, whatever the role. In `letters` it is `[..]`; in
  `nerd` it is the role's glyph, dim, followed by the word `parked`.
- **A test fails if an agent in `roles.toml` has no explicit row.** The fallback is for a
  person's custom role, not for ours. The test reads every `[roles.<name>]` of the repository's
  `roles.toml` and of `examples/roles.mixed.toml`, whose roles are all in the table.

## 3. State by intensity, not colour

| State | The mark | After the name |
|---|---|---|
| working | plain text, bold | as today |
| idle | dim | as today; under `NO_COLOR`, the word `idle` |
| parked | `◌`, dim | as today; under `NO_COLOR`, the word `parked` |
| blocked, or waiting on the person | plain text | the existing marker stays (`▲`, `GlyphHuman`), in `RoleAttention` while plan-lifecycle Q7 keeps that exception, else bold |

- **The TEAM rows** (Work view list and kanban): the mark replaces the state dot. There is no
  green for "working" any more.
- **The Agents panel**: the mark takes the state glyph's column. The panel's state word, already
  drawn after the name, carries the state, in plain text (blocked bold). See Q1.
- **Under `NO_COLOR`**, bold is an attribute busmon's no-colour theme keeps, but faint is not
  drawn (§1). So idle and parked get their word, and a `NO_COLOR` golden holds it.

## 4. The setting

- A new key, `display.role_marks`, in `config/keys.go` (the one registry), with no env name:
  `shapes` (default) | `nerd` | `letters` | `off`.
  - `off` draws no mark, and the TEAM rows keep today's dot. That is the way back.
  - `config.toml` only: the person sets it in Shift+C.
- **Shift+C** shows it in the display group with a one-line preview of the five marks in the
  current mode: `◆ master  ◇ architect  ● coder  ◎ reviewer  ▪ other`.
- **`letters` is chosen automatically** when the locale has no UTF-8
  (`drawCaps().Mode == finedraw.ModeASCII`). That applies to `shapes` and `nerd`; `off` stays off.
- **`display.icons` (the makers' logos) is unchanged** and stays off by default. When both are on,
  the role mark comes first and the maker's icon moves after the name, so two icons are never
  side by side. If the makers' marks are what the person dislikes, the fix is `display.icons = off`,
  the default. This host has `nerd`, set by hand (§1). The operator note says so.

## 5. Width

`◆ ◇ ● ◎ ◌ ▪` are East Asian *ambiguous* width. busmon's `Width` already treats `●` as one cell,
and the marks use it the same way. A test checks that each shape and each nerd rune is one cell
with busmon's `Width` in the default locale, and that a TEAM row is as wide with each of the four
settings. `letters` is wider by its 4-cell pad, and the name column shrinks by 3.

## 6. Tests

- Goldens of the Work view (TEAM rows, list and kanban) at 80 and 120 columns, for `shapes`,
  `nerd` and `letters`. The fixture has every agent of `roles.toml`, plus one custom role, with
  one agent working, one idle, one parked and one waiting on the person.
- A `NO_COLOR` golden of the same fixture, with `shapes`.
- The Agents panel golden updated, with `shapes` and with `shapes` plus `display.icons = nerd`
  (the maker's icon after the name).
- plan-lifecycle step 6's palette test extended to the TEAM rows and the Agents panel's mark
  column: no `RoleOK` on a mark, no per-agent colour.
- Every `roles.toml` agent has a row (§2); every nerd mark is in `IconGlyphs`; the letters are
  unique across the table.
- Width (§5).
- `display.role_marks` in the registry: its values, its default, a bad value refused with its
  reason; `off` draws today's dot; `ModeASCII` forces `letters`.

## 7. Build step

One PR, owner coder. It does not depend on plan-lifecycle step 6. If step 6's palette test is
already in place, it extends that test; otherwise it adds its own palette test for the TEAM rows
and the Agents panel, and step 6 then absorbs it. The work:
- `rolemarks.go`;
- the key in `config/keys.go`;
- the TEAM rows, the Agents panel, and the Shift+C preview;
- the operator-note fragment `docs/operator-notes.d/role-marks.md`: "busmon marks each agent's
  role (`display.role_marks`: shapes, nerd, letters, off); the makers' logos are
  `display.icons`, off by default".

## 8. Questions for the person

- **Q1. The Agents panel's coloured state glyph.** Recommended: replace it with the role mark,
  and let the state word (already shown) carry the state, as on the TEAM rows. This follows the
  colour rule. The alternative is to keep the coloured state glyph and add the mark after it,
  which puts two symbols before every name.
- **Q2. Where else an agent is named.** Recommended: the mark only where the agent is a row's
  subject (TEAM rows, the Agents panel, and an agent's page title), not in Activity's
  `from → to` or in a report's byline, where a mark on every line would be noise. The
  alternative is everywhere a name is drawn.
