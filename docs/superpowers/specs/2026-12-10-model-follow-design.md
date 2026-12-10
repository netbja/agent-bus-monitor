# Profiles follow their model family: resolved at launch, a generation jump confirmed by the person, an audit line, a fallback (model-follow)

- Status: design note r1, not built. Subject `model-follow-spec`. Gate: foureyes, reviewer-codex,
  security.
- Date: 2026-12-10. Author: architect. Base: origin/dev `4ba18f0d`.
- Source: the person's typed reminder `1796853641665-0` ("prendre en compte les derniers modèles de
  llm automatiquement et de façon adaptative suivant les besoins"), relayed by master as task
  `model-follow-spec`.
- Builds on: swaps-history-and-model-drift §10 (`2026-10-17-…`, tier profiles, built in v0.15.2) and
  model-detection (`2026-11-08-model-detection-design.md`, the table's memory, `newer?`, the
  `model-catalogue` check, built). **Keeps** model-detection §3.6's rule: nothing writes
  `roles.toml` by itself.
- Claims: **[code]** origin/dev `4ba18f0d`, file:line; **[probe]** this host's table read with
  `agentbus models --json` on 2026-12-10; **[inferred]** reasoning, no probe.
- Questions for the person: §11, four, French-ready. Steps 1-2 do not wait on them.

## 1. Goal

Today a profile either pins an id or names an alias that only Claude Code knows how to follow.
The other families go stale silently until a launch fails: `agy-review`'s
`gemini-3.8-flash-high` disappeared and the profile was fixed by hand (`roles.toml:141-147`). The
person wants the latest models taken **automatically, by need**. This note makes a profile say
**"this family, this tier and variant, follow it"**; the launch resolves it from the table; moves
inside a generation happen by themselves and are written to the audit; a **new generation**, a
**family never confirmed** or a **downgrade** waits for the person's typed yes; when the table
cannot answer, the launch uses the last confirmed model.

## 2. What exists

| Fact | Where |
|---|---|
| Profile keys `model`, `tier`, `reasoning`, `reasoning_levels`; `model` and `tier` together refused | `rolecfg/config.go:71-77`, `:526-557` |
| A `tier` profile is resolved at **every** launch to `p.Model` (`ResolveTier`); on failure the launch stops with "run agentbus models --refresh, or set model" | `rolecfg/launch.go:556-561`, `:1111-1124` |
| A swap resolves the tier the same way | `cmd/agentbus/swap.go:210-212` |
| `Resolve(provider, tier)`: `FamilyDefault`, else the source's default row, else the **first row of that tier in source order**; another maker's row on the same provider (agy's Claude) is as selectable as the provider's own | `models/models.go:389-430` |
| `Fresh`: a read older than `MaxAge` (7 days) is not trusted | `models/models.go:141-151` |
| `Row` fields: provider, client, id, label, family (set only for another maker's row on agy), tier, default, alias, newer, note: **no generation, no price** | `models/models.go:37-50`; `models/readers.go:264-301` |
| `VersionNewer`, `versionParts`, `ListedNewer` (model-detection §3.3's rule, a hint) | `models/models.go:462-495` |
| `DefaultTiers`: Claude families, `-fast`/`flash-low`/`-mini` fast, `flash` workhorse, `grok-N` frontier, Kimi frontier; nothing matches `gemini-4-hydrogen-*` | `models/models.go:368-385` |
| No profile in `roles.toml` sets `tier` or `reasoning` | `roles.toml:30-147` (survey) |
| Claude profiles use the aliases `opus`, `sonnet`, `haiku`, `fable`, which Claude Code itself follows | `roles.toml:5-7`, `:32-100` |
| The launch exports `AGENT_BUS_MODEL`, `AGENT_BUS_MODEL_TIER`, `AGENT_BUS_REASONING`; `roles doctor` reads the bind's model | `rolecfg/launch.go:671-672`; `modelcheck/doctor.go:148-158` |
| The `model-catalogue` check (hourly) warns on gone, newer, `newer?`, an old source; sentinel proposes, master asks, coder edits | `health/health.go:151`; `health/modelcatalogue.go:58-105` |
| `TestNoProfileWriter`: nothing writes `roles.toml` | `cmd/agentbus/noprofilewriter_test.go:90`; `docs/operator-notes.md:1350` |
| The audit stream `{p}:audit`, `AuditActions`, `AuditAfter` best effort | `bus/audit.go:33-50`, `:153-167` |
| Person-only keys (busmon and admin write): `mergeyes:*`, `promoteyes:*`… | `bus/acl.go:51-57` |

**The live table** [probe, 2026-12-10]:
- google (agy): `gemini-4-hydrogen-{high,xhigh,medium,low}`, **all untiered**: a `tier` profile on
  google cannot resolve today.
- openai: `gpt-6.2-astra` frontier, `gpt-6.2-sol` fast, `gpt-6-luna` **fast**, `gpt-6-astra` legacy.
  `codex-review`, reviewer-codex's profile, pins `gpt-6-luna` (`roles.toml:126-129`): our second
  reviewer runs a fast-tier model while a frontier one is listed. Q4.
- xai: `grok-4.7` was listed, then `removed` (event at `1796738369280`); `grok` pins `grok-4.6`.
- anthropic: the aliases resolve to `claude-*-5-5` (the table's `aliases`), plus
  `claude-fable-5-2[1m]`.

## 3. The profile: what it names

A profile gains one key, **`follow`**, and two selectors:

```toml
[profiles.agy-review]
client = "agy"
provider = "google"
model = "gemini-4-hydrogen-high"   # the floor: the model the person last put here, by a reviewed PR
follow = "generation"              # move up inside this model's generation by itself
```

- **`follow = "generation"`** with `model`: the launch may run a listed model that is the same
  **family**, the same **variant**, the same **generation** and a **higher version** than the
  accepted model (§4). `model` stays the floor and the first accepted model.
- **`follow = "generation"`** with `tier` (and optional **`family`**, **`variant`**): the existing
  tier profile, now with a family filter, so a google tier never resolves to a Claude row agy also
  serves (the `agy-review` comment's rule, `roles.toml:138-139`, enforced instead of written).
- **No `follow`**: today's behaviour, unchanged: `model` is pinned, `tier` resolves at each launch
  (`launch.go:556`).
- **Claude aliases** (`opus`…) are left to Claude Code; `follow` on an alias is refused (it
  already follows). Q1 asks whether a Claude **generation** jump, seen after the fact as an
  `alias` event, should become a confirmation too.

**Definitions** (pure functions in `models`, with tests):
- **family**: `Row.Family` when set, else the provider's own (`anthropic`→claude, `openai`→gpt,
  `google`→gemini, `xai`→grok, `moonshot`→kimi): a new `ProviderFamily` map beside
  `ProviderOfClient` (`models.go:110-112`).
- **version, stem, suffix**: `versionParts` and model-detection §3.3's split; **generation** = the
  first version component (`gemini-4-hydrogen-high` → 4; `gpt-6.2-astra` → 6; `grok-4.6` → 4).
- **variant**: the suffix after the stem's name word, as the split gives it (`-high`, `-astra`,
  `-sol`); two ids of different variants never replace each other (`gemini-4-hydrogen-high` never
  becomes `-low`).
- **candidate**: among the rows of a **fresh** read (`Fresh`, `models.go:145`) with the profile's
  family, tier (when named) and variant, the highest `VersionNewer` one; ties by the source's
  default, then source order (today's `Resolve` rule, kept as the tiebreak).
- **Gemini tiers**: `DefaultTiers` gains `^gemini-\d+(\.\d+)?-[a-z]+-(x?high|medium|low)$` as
  frontier, the effort word as the variant (Q2). Without it a gemini tier profile has no row.

## 4. Accepted model, and what the person confirms

**The accepted model** of a profile is the newer, by `VersionNewer`, of:
1. its `model` in `roles.toml` (the person's, merged through a reviewed PR);
2. its confirmation record **`{p}:modelyes:<profile>`** (§7), written only by busmon's typed
   dialog: `{"id","family","generation","by","at","said"}`;
3. its last **followed** id, `{p}:modelfollow:<profile>` (written by the launch, §6), only when it
   is the same family and generation as 1 or 2.

At launch, with the candidate `c` and the accepted `a`:

| Case | Launch runs | Audit outcome | The person |
|---|---|---|---|
| `c == a` | `a` | none (nothing moved) | — |
| same family, variant and generation, `c` newer | `c` | `followed a → c` | a busmon notice (model-detection §3.6's news path) |
| a **new generation** (`c`'s first component higher) | `a` while listed | `held a (c: new generation)` | a For you card: typed `yes` |
| a **family never accepted** in this project (no record, no floor of that family) | `a` | `held` | typed `yes` |
| `c` **older** than `a` (a row went away, or a planted one) | `a` while listed | `held a (c older)` | nothing unless `a` is gone (§5) |
| **price or quota effect** | — | — | not detectable: the table has no price, and a quota bucket (`7d-fable`, `quota/claudeprobe_test.go:60`) is known only after use. A generation jump is the proxy; Q3 asks whether that is enough |

- The For you card (busmon-kanban §3.2, a person record): `agy-review: gemini-4 → gemini-5-…,
  new generation (listed since <date>) · y confirm`. `y` opens a typed dialog (type the profile
  name), as merge-ready's yes (`merge_keys.go:74-95`); the dialog writes `modelyes:<profile>`.
  Confirming a generation does **not** write `roles.toml`; the floor PR stays a normal step if
  the person wants the file to say it (model-detection §3.6 unchanged).
- The `model-catalogue` check (hourly) judges every follow profile the same way
  (`health/modelcatalogue.go:58`), so the card appears before a launch needs it; sentinel's
  proposal path stays for pinned profiles only.

## 5. Fallback

| Situation | Launch | Audit / signal |
|---|---|---|
| the table cannot say (read failed, older than `MaxAge`, missing file) | the accepted model, **without** a table check | `stale: ran a` (today it fails, `launch.go:1121`) |
| the accepted model is **gone** (absent from a fresh, non-partial read) and a same-generation candidate exists | the candidate | `followed a → c (a gone)` |
| gone, and only a new generation is listed | the profile's existing fallback chain (`options.fallback`, `fallback_profiles`, the swap) | `fallback`; an **urgent** For you card: "its next launch fails without your yes" |
| gone, nothing listed, no fallback | refused, with the table's state (today's message) | `refused` |

The client is the last judge: an id the client refuses fails as today, after the audit line.

## 6. The audit line

- `AuditActions` gains **`model-follow`** (`bus/audit.go:37-50`).
- `agentbus roles launch` writes it after resolution and before `exec`, with `AuditAfter` (best
  effort: a failed audit never stops a launch, `audit.go:163`): actor the role, target the
  profile, outcome `followed|held|stale|fallback|refused`, detail `<a> → <c> (<reason>)`.
- On `followed`, it also writes `{p}:modelfollow:<profile>` = `c` (§4.3), so the next launch
  starts from it.
- busmon's Audit list (History, `a`) shows it; `AGENT_BUS_MODEL` keeps recording the id run.

## 7. Authority

Two grants: **(G1)** the launch may run a model the person did not name; **(G2)** a typed yes
allows a generation jump.

| Input | Names or proves | Who can write it | Holds under ACL users | Holds without (today's default user) |
|---|---|---|---|---|
| `roles.toml` `model`, `follow`, `family`, `variant` | the floor and the will to follow | the person through a reviewed PR; any local process of the person's uid on disk | yes (git review) | yes (git review) |
| `~/.cache/agentbus/models.json` | which ids exist | **any process of the person's uid**: every agent can run `agentbus models --refresh`, or write the file | **no** | **no** |
| `{p}:modelyes:<profile>` | the person's yes to a generation | busmon and admin (`aclPersonOnly` gains `modelyes:*`, `bus/acl.go:51`) | yes | **no**: any client writes it, as `mergeyes:*` today |
| `{p}:modelfollow:<profile>` | the last followed id | the launching agent's user | no | no |

Because the table and `modelfollow` are agent-writable, **G1 is bounded by the rule, not by the
input**: a planted row can only move a profile up inside its own family, variant and generation,
to an id the client must still accept; a downgrade, another family or a new generation is never
taken from those inputs alone. `modelfollow` is ignored unless it is the floor's or the
record's family and generation (§4.3). G2 rests on `modelyes`, which is a proof only where ACL
users are on, exactly as merge-ready's yes (memory `typed-yes-not-a-proof`); without them it is
a trail. Who matches G1: every profile with `follow` set; today none, step 4 proposes
`agy-review` and, on Q4, `codex-review`.

## 8. Adaptation "by need"

"By need" is decided per role, in `roles.toml`, not per turn: which tier and which effort each role
needs. Proposal (Q3), consistent with harness-audit Q4:

| Role | Need | Model | `reasoning` |
|---|---|---|---|
| architect, security, foureyes | judgment over long text | frontier | high |
| coder, coder2 | code, tests | frontier | medium |
| master, docs, deploy | routing, prose | workhorse | medium (docs low) |
| sentinel | a daily check | fast | low |
| reviewer-codex | the second, independent review | openai frontier, `follow` | high |
| ui-agy | a second maker's eye | google frontier `-high`, `follow` | default |

A per-task bump (master pops a role on a higher tier for one hard task) is not in this note: it is
a swap (`agentbus swap`), already audited by the swap ledger.

## 9. Tests (the disposable broker for every Redis case)

- `models`: `ProviderFamily`; generation, variant and candidate on table-driven ids (every example
  of model-detection §3.3, plus `gemini-4-hydrogen-high` → `gemini-4.1-hydrogen-high` follows,
  → `gemini-5-…-high` holds, → `-low` never, `gpt-6-luna` → `gpt-6.2-luna` follows); the gemini
  tier rule; a google tier with a family never returns a `claude-*` row.
- `rolecfg`: `follow` parsed; `follow` on a Claude alias refused; `follow` with neither `model`
  nor `tier` refused; each row of §4's table and §5's table with a fake `ResolveTier`/table and a
  fake record reader (no broker): the argv's `--model` and the outcome.
- With `AGENTBUS_TEST_REDIS_URL`: the audit entry's fields and its hash chain; `modelfollow`
  written on `followed` only; `modelyes:*` refused to an agent ACL user and accepted from busmon's
  (`aclsync_contract_test.go`); the launch still runs when the audit write fails.
- busmon: the For you card and its typed dialog write `modelyes:<profile>`; a wrong name cancels;
  under `AGENT_BUS_AGENT` refused (`agentcaller.Refuse`, `merge_keys.go:61-69`).
- `TestNoProfileWriter` still passes: no step writes `roles.toml`.

## 10. Steps (small PRs into dev)

1. `models`: `ProviderFamily`, generation, variant, candidate, the gemini tier rule (pure).
2. `rolecfg`: `follow`, `family`, `variant` keys and the accepted/candidate decision with fakes;
   the stale-table fallback (§5 row 1).
3. Bus: `modelyes:*` person-only, `modelfollow:*`, `model-follow` audit action, written by
   `roles launch`. **Security on this step.**
4. The `model-catalogue` check judges follow profiles; busmon's card and typed dialog (after
   busmon-kanban step 3, which owns For you's placement). **Security on this step.**
5. `roles.toml`: `agy-review` (and per Q4 `codex-review`) set `follow`; the roles of §8 per Q3;
   master and sentinel skills and an operator-notes fragment.

## 11. Questions for the person

**Q1, les alias Claude.** `opus`, `sonnet` et `haiku` suivent déjà le dernier modèle, choisi par
Claude Code lui-même ; busmon ne voit le changement qu'après coup. Un passage à une nouvelle
génération (Opus 5 → 6) :
1. Annoncé (notice busmon et ligne d'audit), sans confirmation : on garde les alias (recommandé)
2. Confirmé comme les autres familles : les profils Claude passent à des identifiants exacts suivis
   par busmon
3. Autre

**Q2, les niveaux Gemini.** `agy models` liste `gemini-4-hydrogen-high`, `-xhigh`, `-medium`,
`-low`, sans niveau. Proposition : toutes `frontier`, et le suffixe (high, xhigh…) est la
variante que le profil garde :
1. Oui (recommandé)
2. `-low` en `fast`, `-medium` en `workhorse`, les autres en `frontier`
3. Autre

**Q3, le besoin par rôle.** Le tableau du §8 (niveau et effort par rôle) ; une nouvelle génération
demande ton oui, et faute de prix connu, c'est elle qui sert d'alerte coût/quota :
1. D'accord avec le tableau et avec la génération comme alerte coût (recommandé)
2. D'accord avec le tableau, mais je veux aussi confirmer tout changement de modèle, même dans une
   génération
3. Autre

**Q4, reviewer-codex.** Il tourne sur `gpt-6-luna`, rangé `fast` par Codex, alors que
`gpt-6.2-astra` (`frontier`) est listé. Pour le relecteur indépendant :
1. Passer `codex-review` sur `gpt-6.2-astra` avec `follow` (recommandé)
2. Garder `gpt-6-luna` (plus rapide, moins de quota)
3. Autre
