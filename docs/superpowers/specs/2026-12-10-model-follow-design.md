# Profiles follow their model family: resolved at launch, a generation jump confirmed by the person, an audit line, a fallback (model-follow)

- Status: design note r3, not built. Subject `model-follow-spec`. Gate: foureyes, reviewer-codex,
  security.
  - r3, reviewer-codex r2 (reject at 0a5a200a): §1 says which change needs a typed yes (a table
    proposal) and which a floor PR (another family, a variant, a downgrade); §5's fallback runs on
    every launch until the person acts, and the card says so; with no fallback profile the card is
    the urgent one. foureyes r2 nits 1 and 3 taken (a gone followed id runs the base; step 1's
    words).
  - r2, foureyes r1 (reject at 3f4f4949, F1-F4): the variant and generation defined on
    `versionSplit`, with two comparisons, `follows` (automatic, `VersionNewer`, whole suffix) and
    `line-newer` (a card, codename free) (§3); `modelyes` replaces the floor and every record is
    bound to its floor, so a downgrade PR takes effect (§4); `follow` requires `model`, and the
    stale-table fallback applies to follow profiles only (§3, §5).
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
inside a generation happen by themselves and are written to the audit; the table alone never
changes more than that. Two acts of the person change more (r3, reviewer-codex):
- **a typed yes** in busmon, for what the table proposes: a new generation or a new codename of
  the same family and variant (§4);
- **a reviewed PR to the floor** (`model` in `roles.toml`), for everything else: another family,
  another variant, or a downgrade. A PR is the person's decision through review, as every
  `roles.toml` change is today (model-detection §3.6); it needs no typed yes on top.

When the table cannot answer, the launch uses the accepted model (§5).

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

A profile gains one key, **`follow`**, and needs a **`model`** with it:

```toml
[profiles.agy-review]
client = "agy"
provider = "google"
model = "gemini-4-hydrogen-high"   # the floor: the model the person last put here, by a reviewed PR
follow = "generation"              # move up inside this model's line and generation by itself
```

- **`follow = "generation"` requires `model`** (r2, foureyes F4): the floor is the person's own
  statement of family, line and variant, so every launch has an accepted model (§4). `follow`
  with `tier`, or with neither, is refused at load (`rolecfg/config.go:526-557`'s checks). "The
  latest high of google" is written as that floor plus `follow`: the id says the family and the
  variant, the table says its tier.
- **No `follow`**: today's behaviour, unchanged: `model` pinned, `tier` resolved at each launch and
  failing on a stale table (`launch.go:556`, `:1121`). The one addition for plain tier profiles is
  an optional **`family`** filter, so a google tier never resolves to a Claude row agy also serves
  (the rule `roles.toml:138-139` writes in a comment).
- **Claude aliases** (`opus`…) are left to Claude Code; `follow` on an alias is refused (it
  already follows). Q1 asks whether a Claude **generation** jump, seen after the fact as an
  `alias` event, should become a confirmation too.

**The split** is `versionSplit` (`models/models.go:457`) on `BaseID`: `prefix`, `version`,
`suffix`. For `gemini-4-hydrogen-high`: `gemini-`, `4`, `-hydrogen-high`; for `gpt-6.2-astra`:
`gpt-`, `6.2`, `-astra`; for `grok-4.6`: `grok-`, `4.6`, ``. From it, in `models`, pure:
- **generation**: the version's first component (`4`, `6`, `4`).
- **variant**: the suffix's last `-` word (`high`, `astra`, ``); **codename**: the suffix before it
  (`-hydrogen`, ``, ``). The variant is what the profile keeps: `-high` never becomes `-low`.
- **family**: `Row.Family` when set, else the provider's own (`anthropic`→claude, `openai`→gpt,
  `google`→gemini, `xai`→grok, `moonshot`→kimi): a `ProviderFamily` map beside `ProviderOfClient`
  (`models.go:110-112`).

**A well-formed id** (security r3 S1). `VersionNewer` compares `BaseID`s (`models.go:462-463`),
and `BaseID` drops everything from the first `[` and a trailing date (`models.go:442-451`), so on
its own it would let `gemini-4.1-hydrogen-high[<any bytes>]` or `gemini-4.1-hydrogen-high-20261210`
"follow". Every id this note takes from the table or from a record (a candidate `c`, a proposal
`n`, a `modelyes` or `modelfollow` id) is first checked, in `models`, pure:
- `id == BaseID(id) + bracket(a)`, where `bracket(a)` is the accepted id's own `[…]` tail (empty
  for every non-Claude id): no dated tail, no bracket the profile did not already carry;
- `BaseID(id)` matches `^[a-z0-9][a-z0-9./-]{0,63}$` and `bracket(a)` matches
  `^(\[[a-z0-9]{1,8}\])?$`. The live table holds 51 ids [probe, `~/.cache/agentbus/models.json`,
  2026-12-10]: all pass but `claude-fable-5-2[1m]` (a bracket tail, allowed when `a` carries the
  same `[1m]`); the `/` is for `kimi-code/k3` and its siblings.

An ill-formed row is never a candidate nor a proposal, and an ill-formed record is invalid (§4).
So the argv `--model`, `AGENT_BUS_MODEL`, the audit detail, the card and the Audit list only ever
carry checked ids, besides busmon's own `DetailText` on display.

**Two comparisons**, both on a fresh read (`Fresh`, `models.go:145`), over well-formed ids only:
- **follows** (`a` → `c`, automatic): `VersionNewer(a, c)` (`models.go:462-480`: the same prefix
  and the **whole** suffix, codename included, and a higher version) **and** the same generation.
  `gemini-4-hydrogen-high` → `gemini-4.1-hydrogen-high` follows; `gpt-6-luna` → `gpt-6.2-luna`
  follows.
- **line-newer** (`a` → `c`, a card, never automatic): the same family and prefix, the same
  variant, a higher version tuple, the codename free. It catches what `follows` cannot:
  `gemini-5-helium-high` (new generation and codename), `gemini-4.1-helium-high` (same generation,
  new codename). The highest line-newer id that does not follow is the **proposal**.
- Ties (two ids of one version) go to the source's default, then source order, today's `Resolve`
  tiebreak (`models.go:389-430`).
- **Gemini tiers**: `DefaultTiers` gains `^gemini-\d+(\.\d+)?-[a-z]+-(x?high|medium|low)$` as
  frontier (Q2), so a gemini row has a tier for `models check`; `follow` itself does not need one.

## 4. Accepted model, and what the person confirms

Three inputs, each **bound to the floor** it was made over (r2, foureyes F2, F3):
1. the **floor**: `model` in `roles.toml` (the person's, merged through a reviewed PR);
2. **`{p}:modelyes:<profile>`** = `{"id","floor","by","at","said"}`, written only by busmon's typed
   dialog (§7); **valid** when its `floor` is today's floor and its `id` is well-formed (§3);
3. **`{p}:modelfollow:<profile>`** = `{"id","floor","base"}`, written by the launch on `followed`;
   **valid** when its `floor` is today's floor, its `base` is today's base (below), its `id` is
   well-formed, and `base` → `id` **follows** (§3): same prefix, whole suffix, variant, generation, higher version.

Then, with no comparison between incomparable ids:
- **base** = the valid `modelyes`'s id, else the floor. A typed yes *replaces* the floor; it is not
  "newer than" it, so a yes to `gemini-5-helium-high` takes effect (F2a).
- **accepted** `a` = the valid `modelfollow`'s id, else the base. An invalid record (another
  floor, another base, another variant, a downgrade, an id that does not follow) is ignored, so a
  planted `modelfollow` can only name what the rule would have followed anyway (F2b).
- **A PR that changes the floor** (a deliberate downgrade from a costly generation, say) makes both
  records invalid: the next launch runs the new floor (F3). Nothing deletes them; they are
  overwritten at the next yes or follow.

At launch, with `c` the highest listed id that **follows** `a`, and `n` the proposal (§3):

| Case | Launch runs | Audit outcome | The person |
|---|---|---|---|
| nothing follows `a`, no proposal | `a` | none (nothing moved) | — |
| `c` follows `a` | `c`; `modelfollow` = `{c, floor, base}` | `followed a → c` | a busmon notice (model-detection §3.6's news path) |
| a proposal `n` (new generation or codename) | `a` (or `c` if one follows) | `held a (n: new generation)` | a For you card: typed `yes` |
| a family never run on the bus | — | — | reached only by a floor PR (the person's reviewed change); neither comparison ever crosses a family |
| `a` older than a listed id of another variant or family | `a` | none | — (never a candidate) |
| **price or quota effect** | — | — | not detectable: the table has no price, and a quota bucket (`7d-fable`, `quota/claudeprobe_test.go:60`) is known only after use. A generation jump is the proxy; Q3 asks whether that is enough |

- The For you card (busmon-kanban §3.2, a person record): `agy-review: gemini-4-hydrogen-high →
  gemini-5-helium-high, new generation (listed since <date>) · y confirm`. `y` opens a typed dialog
  (type the profile name), as merge-ready's yes (`merge_keys.go:74-95`); the dialog writes
  `modelyes:<profile>` with today's floor. It does **not** write `roles.toml`; a floor PR stays a
  normal step if the person wants the file to say it (model-detection §3.6 unchanged).
- The `model-catalogue` check (hourly) judges every follow profile the same way
  (`health/modelcatalogue.go:58`), so the card appears before a launch needs it; sentinel's
  proposal path stays for pinned profiles only.

## 5. Fallback (follow profiles only)

Profiles without `follow` keep today's behaviour exactly: a pinned `model` launches with no table
read; a `tier` fails on a stale table (`launch.go:1121`). For a follow profile, `a` always exists
(§3: `model` is required):

The **fallback profile** is the role's `fallback_profiles` (the swap's list, `roles.toml:365-367`
for concierge); a client's own `options.fallback` (Claude's `--fallback-model`) is not one here.

| Situation | Launch | Audit / signal |
|---|---|---|
| the table cannot say (read failed, older than `MaxAge`, missing file) | `a`, without a table check | `stale: ran a` |
| `a` is **gone** (absent from a fresh, non-partial read) and `c` follows it | `c` | `followed a → c (a gone)` |
| `a` was a followed id (`modelfollow`), is gone, nothing follows it, and the base is listed | the base (the floor, or the valid `modelyes`) | `held: a gone, ran base` (foureyes r2 nit) |
| gone, only a proposal `n` listed, the role has a fallback profile | the fallback profile, **every launch until the person acts** (not one-shot) | `fallback`; a For you card: "`<profile>` runs on `<fallback>` until you confirm `n` (y) or change the floor" |
| gone, only a proposal listed, no fallback profile | refused, with the table's state | `refused`; an **urgent** For you card: "its next launch fails until you confirm `n` (y) or change the floor" |
| gone, nothing listed | the fallback profile if any, else refused (today's message) | `fallback` or `refused` |

The client is the last judge: an id the client refuses fails as today, after the audit line.

## 6. The audit line

- `AuditActions` gains **`model-follow`** (`bus/audit.go:37-50`).
- `agentbus roles launch` writes it after resolution and before `exec`, with `AuditAfter` (best
  effort: a failed audit never stops a launch, `audit.go:163`): actor the role, target the
  profile, outcome `followed|held|stale|fallback|refused`, detail `<a> → <c> (<reason>)`.
- On `followed`, it also writes `{p}:modelfollow:<profile>` = `{c, floor, base}` (§4), so the next
  launch starts from it while the floor and base hold.
- busmon's Audit list (History, `a`) shows it; `AGENT_BUS_MODEL` keeps recording the id run.

## 7. Authority

Two grants: **(G1)** the launch may run a model the person did not name; **(G2)** a typed yes
allows a generation jump.

| Input | Names or proves | Who can write it | Holds under ACL users | Holds without (today's default user) |
|---|---|---|---|---|
| `roles.toml` `model`, `follow`, `family` | the floor and the will to follow | the person through a reviewed PR; any local process of the person's uid on disk | yes (git review) | yes (git review) |
| `~/.cache/agentbus/models.json` | which ids exist | **any process of the person's uid**: every agent can run `agentbus models --refresh`, or write the file | **no** | **no** |
| `{p}:modelyes:<profile>` | the person's yes to a proposal, bound to a floor | busmon and admin (`aclPersonOnly` gains `modelyes:*`, `bus/acl.go:51`) | yes | **no**: any client writes it, as `mergeyes:*` today |
| `{p}:modelfollow:<profile>` | the last followed id | the launching agent's user | no | no |

Because the table and `modelfollow` are agent-writable, **G1 is bounded by the rule, not by the
input**: a planted row or a planted `modelfollow` can only move a profile to an id that
**follows** the base (same prefix, whole suffix, generation, a higher version) and is
well-formed (§3: no bracket or dated tail of its own, a strict charset), which the client must
still accept; a downgrade, another variant or codename, another family or a new generation
is never taken from those inputs alone, and a record bound to another floor or base is ignored
(§4). `modelfollow:*` needs no new ACL rule: agents write every key outside the excluded sets
(`bus/acl.go:97`). G2 rests on `modelyes`, which is a proof only where ACL
users are on, exactly as merge-ready's yes (memory `typed-yes-not-a-proof`); without them it is
a trail.

**What the table still decides** (security r3 S2): the bound above covers *which id runs*. The
same agent-writable table also decides whether `a` is **gone** (§5): a rewritten `models.json`
that drops `a` and lists a proposal puts the role on its fallback profile on every launch, or
refuses it when it has none (reviewer-codex off its reviewer model, say). That is an availability
effect, not a model choice: the fallback profile is itself the person's, in reviewed
`roles.toml`, and nothing runs an id the rule did not allow. It is made visible, not prevented:
each such launch writes the `fallback` or `refused` audit outcome, and the For you card (urgent
when refused) names the profile and the missing id, so the person sees it at the next poll and
can check with `agentbus models --refresh`. Requiring a live client read before acting on "gone"
was weighed and not taken: the table *is* that read, cached, and a second read at every launch
would cost each launch a client round trip for an effect the person already sees.

Who matches G1: every profile with `follow` set; today none, step 4 proposes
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

- `models`: `ProviderFamily`; generation, variant, codename on table-driven ids; `follows` and
  `line-newer` on every example of model-detection §3.3 plus: `gemini-4-hydrogen-high` →
  `gemini-4.1-hydrogen-high` follows; → `gemini-4.1-helium-high` line-newer, not follows; →
  `gemini-5-helium-high` line-newer, not follows; → `gemini-4.1-hydrogen-low` neither;
  `gpt-6-luna` → `gpt-6.2-luna` follows; → `gpt-6.2-astra` neither; the gemini tier rule; a google
  tier with a family never returns a `claude-*` row. Well-formed ids (security r3 S1): a planted
  row `gemini-4.1-hydrogen-high[x]`, `gemini-4.1-hydrogen-high-20261210`, one holding ESC or a
  bidi control, and `gemini-4.1-hydrogen-high --flag` is never a candidate nor a proposal;
  `claude-fable-5-3[1m]` follows `claude-fable-5-2[1m]`, and `claude-fable-5-3[2m]` does not.
- `rolecfg`: `follow` parsed; `follow` on a Claude alias, with `tier`, or without `model` refused;
  each row of §4's and §5's tables with a fake table and a fake record reader (no broker): the
  argv's `--model` and the outcome. The record fixtures: a `modelyes` to a new codename becomes
  the base; a `modelyes` or `modelfollow` made over another floor is ignored (the floor lowered by
  a PR runs the new floor); a `modelfollow` of another variant, of a lower version, or whose base
  is not today's is ignored; a `modelfollow` or `modelyes` whose id has a bracket or dated tail of
  its own, or an ESC byte, is ignored; a profile without `follow` and a stale table: a pinned `model`
  launches, a `tier` fails as today. §5's rows: a gone followed id runs the base; a gone `a` with only a proposal
  runs the fallback profile on two launches in a row (not one-shot) and refuses without one; a
  table rewritten to drop `a` writes the `fallback` outcome and raises the card (§7, S2).
- With `AGENTBUS_TEST_REDIS_URL`: the audit entry's fields and its hash chain; `modelfollow`
  written on `followed` only; `modelyes:*` refused to an agent ACL user and accepted from busmon's
  (`aclsync_contract_test.go`); the launch still runs when the audit write fails.
- busmon: the For you card and its typed dialog write `modelyes:<profile>`; a wrong name cancels;
  under `AGENT_BUS_AGENT` refused (`agentcaller.Refuse`, `merge_keys.go:61-69`).
- `TestNoProfileWriter` still passes: no step writes `roles.toml`.

## 10. Steps (small PRs into dev)

1. `models`: the well-formed id check, `ProviderFamily`, generation, variant, codename, `follows`, `line-newer`, the proposal,
   the gemini tier rule (pure).
2. `rolecfg`: `follow` and `family` keys and the accepted/candidate decision with fakes; the
   stale-table fallback for follow profiles (§5 row 1).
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
