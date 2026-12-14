# Profiles follow their model family: resolved at launch, a generation jump confirmed by the person, an audit line, a fallback (model-follow)

- Status: design note r4; step 1 built (#1143). Subject `model-follow-spec`, r4 `model-follow-answers`.
  Gate: foureyes, reviewer-codex, security.
  - r4, the person's typed answers to §11 (ask `1797227424386-0`; entries `1797235632717-0` Q1,
    `1797235768870-0` Q2, `1797235794822-0` Q3, `1797235814279-0` Q4, each `typed=yes`, from the
    person, relayed by master as task `model-follow-answers`, directive `1797235843375-0`): Claude
    aliases kept, a generation change announced, then judged on 7 days before and after (§6.1);
    Gemini levels apart (§3); §8's table agreed (§8); `codex-review` on `gpt-6.2-astra` with
    `follow` (§8, step 5). §10 says which step carries each; §6.1 says which data does not exist
    yet. Claims tagged **[code]** below are read on origin/dev `e21eb880`. foureyes r1 (reject at
    61c5a1f7): §3 places the Gemini rules after the flash rules, so flash rows keep their tiers,
    with §9's test and Q2's condition (a check of fast and workhorse) in step 2.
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
- Questions for the person: §11, four, **answered** (r4).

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
  already follows). A Claude **generation** jump is **announced, not confirmed** (Q1, the person:
  option 1, "keep aliases"): §6.1. A person who wants to freeze a role writes an exact id in
  that profile's `model` (`model = "claude-opus-5-5"`), which pins it as today: `roles.toml:6`
  already says so [code], so the "optional per-profile pin, off by default" needs no new key,
  and no shipped profile changes.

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
- **Gemini tiers** (Q2, the person: option 2, levels apart): `DefaultTiers` gains, in this
  order (the first match wins, `models/models.go:330` [code]),
  `^gemini-\d+(\.\d+)?-[a-z]+-low$` fast, `^gemini-\d+(\.\d+)?-[a-z]+-medium$` workhorse, and
  `^gemini-\d+(\.\d+)?-[a-z]+-[a-z]+$` frontier (`-high`, `-xhigh` and any other level), so a gemini
  row has a tier for `models check` and for a plain `tier` profile. **They go after the two
  existing size rules**, `-fast$|flash-low$|-mini$` fast and `flash` workhorse
  (`models/models.go:377-378` [code], "Gemini's sizes"), never before: the new patterns also match
  a flash id (`gemini-3.8-flash-high`, listed on this host beside `gemini-4-hydrogen-*`
  [probe, foureyes r1]), and Q2 asked only about the `gemini-4-hydrogen-*` levels (§11). So a
  flash row keeps today's tier (`-low` fast, `-medium` and `-high` workhorse), and a google
  `tier = "frontier"` profile never resolves to a flash row: `Resolve` takes the source's default
  in the tier, else the tier's first row in source order, not the newest (`models.go:392-395`
  [code]): were a flash row in frontier, it could be the one chosen. The person's answer adds a condition: check
  that fast and workhorse match the capabilities expected ("nécessite de vérifier que les
  catégories fast et workhorse correspondent bien aux capacités attendues"); step 2's PR lists
  every google row of the live table with its tier, before and after, for that check. The tier classifies a row; it
  never rewrites a profile's id: a follow profile keeps its suffix as its variant (`-high` stays
  `-high`, never downgraded to `-low`), as above. A row whose own note or label names a tier keeps
  that one (`tierFromText` runs first, `models/models.go:340-343` [code]). `follow` itself does
  not need a tier.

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
| **price or quota effect** | — | — | not detectable: the table has no price, and a quota bucket (`7d-fable`, `quota/claudeprobe_test.go:60`) is known only after use. A generation jump is the proxy, and the person agreed (Q3) |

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

### 6.1 A Claude generation change, announced, then judged (Q1)

The person's answer (Q1, option 1): the aliases stay; busmon announces a change and judges it
afterwards; pinning is suggested only on a clear regression.

**Detection.** The resolved id per agent is the model the client reports. For Claude Code it is
the transcript's last assistant `message.model` (`usage/transcript.go:166`, `usage/agents.go:44`
[code]), which the dispatcher's usage chore writes every 15 minutes to `{p}:usage` as
`UsageSnapshot.Model` (`internal/dispatchsvc/healthchores.go:24-33`, `dispatch/health.go:83`
[code]). That record holds **the latest id only**: a change overwrites it, with no old id and no
date [code: `bus/stream.go:233-252`; `FencedSetUsage`, `bus/stream.go:1246`, sets the agent's one field]. So a new
record is needed: **`{p}:modelseen`**, `agent → {"id","since","prev","prev_since"}`, written by the
same chore under the dispatch lease (fenced, Redis `TIME`) when the id it reads differs from the
recorded one by **family or generation** (§3's split on `BaseID`; a dated tail or a `[1m]` alone is
no change). A non-Claude agent's id comes from its launch (`AGENT_BUS_MODEL`, the snapshot's
`Model` [code: `bus/stream.go:114-117`]); it changes only at a relaunch, where §6's audit line
already says it. The `alias` events of the machine's table (`models/models.go:78-86`, `From` →
`To`, `At` [code]) date an alias move machine-wide, not per agent: they confirm, they do not
replace, the per-agent record.

**The announcement.** On a recorded change: one **For you notice card**, a person record that
stays until read (busmon-kanban §3.2), "`<agent>`: `<prev>` → `<id>`, new generation, since
`<date>`", no key to press but read; and one **audit line** (Activity and the Audit list):
`AuditActions` gains `model-seen`, actor the dispatcher, target the agent, detail
`<prev> → <id> (<date>)`. The dispatcher writes it with `AuditAfter` as §6's line.

**The comparison** (7 days before, 7 days after, per agent), shown on the card once the 7 days
after have passed. Each measure and what exists to read it:

| Measure | What exists today | Missing |
|---|---|---|
| reject rate: rejects of the agent's own heads over its verdicts | the ledger: every verdict has `Author`, `Decision`, `TS` (`bus/stream.go:183-190` [code]), capped at 10000 entries (`bus/bus.go:57-63`, `bus.verdict_max` [code]); the live ledger holds about 3,600 approves (foureyes' count, 2026-12-14), so 14 days fit [inferred] | nothing: computable from the ledger |
| CI red: the agent's PRs whose CI went red | the merge queue's items carry `CI` and `CIRed`, but only for the PRs in the queue **now**: each successful pass replaces the items (`FencedPutMergeQueue`, `bus/mergequeue.go:315-318` [code]); the plan timeline reads that same current item (`plan/timeline.go:84-93` [code]) | **a CI history**: no record keeps a PR's red after it leaves the queue. A new one is needed (per head: author, red or green, at), written by the merge-queue pass |
| tokens per task | `{p}:tokens`: `<day>\|<agent>\|<provider>` rows, the last 8 days (`bus/tokens.go:22-24`, `dispatch/tokens.go:34-35` [code]) | **per task**: no token is attributed to a task. And 8 days cannot hold the 7 before once the 7 after have passed. Needed: the before-window's totals frozen into `{p}:modelseen` at the change, and a task count per agent and window from the board's done requests (`AcceptedAt`, `RespondedAt`, `bus/requests.go:29-31` [code]) to divide by. Tokens per task is then an average per window, not a true attribution [inferred] |
| quota per task | `{p}:quota:hist` (account-window readings, `bus/tokens.go:32-34` [code]): per provider and account, **not per agent** | **per agent**: an account window mixes every agent on it; it can be shown beside the others, never charged to one agent [inferred] |

**A clear regression**, the only case where the card suggests pinning (the card's text names the
exact id to write in the profile's `model`, the person's PR, §1; nothing writes `roles.toml`):
the reject rate after exceeds before by at least 15 points with at least 10 verdicts on each
side, or the CI red share by the same, or tokens per task rises by half with at least 5 tasks on
each side. Below those counts the card says "too few to judge". These thresholds are this note's
proposal [inferred], set once the data of steps 6-7 exists; the person can change them.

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

Who matches G1: every profile with `follow` set; today none, step 5 sets it on `agy-review` and
on `codex-review` (Q4, the person: "passer à astra").

## 8. Adaptation "by need"

"By need" is decided per role, in `roles.toml`, not per turn: which tier and which effort each role
needs. **Agreed by the person** (Q3: "D'accord"), with a new generation as the cost and quota alert,
consistent with harness-audit Q4:

| Role | Need | Model | `reasoning` |
|---|---|---|---|
| architect, security, foureyes | judgment over long text | frontier | high |
| coder, coder2 | code, tests | frontier | medium |
| master, docs, deploy | routing, prose | workhorse | medium (docs low) |
| sentinel | a daily check | fast | low |
| reviewer-codex | the second, independent review | openai frontier: `codex-review` on `gpt-6.2-astra`, `follow` (Q4) | high |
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
- Gemini tiers (Q2): `gemini-4-hydrogen-low` fast, `-medium` workhorse, `-high` and `-xhigh`
  frontier, a row whose note names a tier keeps it; a follow profile on `-high` never resolves to
  `-low` or `-medium`. Flash rows keep today's tiers: `gemini-3.8-flash-high`, `-medium`, `-low`
  stay workhorse, workhorse, fast; with flash and hydrogen rows in one source (flash first in
  source order, no default), a google `tier = "frontier"` profile resolves to a hydrogen row, never
  a flash one.
- Q1 (§6.1), with the disposable broker: an agent whose usage id moves `claude-opus-5-5` →
  `claude-opus-6-0` writes `{p}:modelseen` (prev, id, both dates), one notice card and one
  `model-seen` audit line; a move within a generation (`claude-opus-5-5` → `claude-opus-5-6`), a
  dated tail or a `[1m]` alone writes none; a second pass with the same id writes nothing again;
  the card stays until read; the comparison says "too few to judge" under the counts, and suggests
  pinning only past a threshold, naming the exact id; a profile pinned to an exact id (no alias)
  is announced the same way and never told to pin again.
- `TestNoProfileWriter` still passes: no step writes `roles.toml`.

## 10. Steps (small PRs into dev)

1. `models`: the well-formed id check, `ProviderFamily`, generation, variant, codename, `follows`, `line-newer`, the proposal
   (pure). **Built** (#1143), the gemini tier rule left out while Q2 was open.
2. `rolecfg`: `follow` and `family` keys and the accepted/candidate decision with fakes; the
   stale-table fallback for follow profiles (§5 row 1). **Plus** the Gemini tier rules as Q2
   answered (§3, in `models`, pure, after the flash rules), the §9 tests that flash rows keep
   their tiers and that a google tier with a family never returns a `claude-*` row; its PR lists
   the live table's google rows with their tier before and after (Q2's condition).
3. Bus: `modelyes:*` person-only, `modelfollow:*`, `model-follow` audit action, written by
   `roles launch`. **Security on this step.**
4. The `model-catalogue` check judges follow profiles; busmon's card and typed dialog (after
   busmon-kanban step 3, which owns For you's placement). **Security on this step.**
5. `roles.toml`: `agy-review` sets `follow`; `codex-review` moves to `gpt-6.2-astra` with `follow`
   (Q4); the roles of §8 per Q3; master and sentinel skills and an operator-notes fragment.
6. Q1's announcement (§6.1): `{p}:modelseen` written by the usage chore on a family or generation
   change, the `model-seen` audit action, busmon's notice card (after busmon-kanban step 3, as
   step 4). **Security on this step** (a new dispatcher-written record and a person card).
7. Q1's comparison (§6.1): the CI history record written by the merge-queue pass, the frozen
   before-window in `{p}:modelseen`, the per-window task count, the card's measures and the
   pin suggestion. Its thresholds are put to the person with the first real data.

The optional exact-id pin (Q1) needs no step: `model = "<exact id>"` pins today (`roles.toml:6`).

## 11. Questions for the person

**Answered** (r4), each typed in busmon (ask `1797227424386-0`):
- **Q1** (`1797235632717-0`): option 1, announce only and keep the aliases; busmon detects the
  resolved id per agent and, on a family or generation change, shows one For you card until read
  and an Activity/audit line (agent, old → new id, date); then compares 7 days before and after
  for that agent (reject rate, CI red, tokens/quota per task), and suggests pinning only on a
  clear regression; an optional per-profile pin (`model` = exact id), off by default. §3, §6.1,
  steps 6-7.
- **Q2** (`1797235768870-0`): option 2, levels apart (`-low` fast, `-medium` workhorse, the others
  frontier), the profile keeping its suffix, never downgraded, on the condition that fast and
  workhorse are checked against the capabilities expected. §3 (flash rows unchanged), step 2.
- **Q3** (`1797235794822-0`): "D'accord", option 1, §8's table and a new generation as the cost
  alert. §8, step 5.
- **Q4** (`1797235814279-0`): "Passer à astra", option 1, `codex-review` on `gpt-6.2-astra` with
  `follow`. §8, step 5.

The questions as they were asked:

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
