# Auto-pop: a pop role that is not running is relaunched when work is addressed to it (auto-pop)

- Status: design note r3, not built. Subject `auto-pop-spec`. Gate: foureyes, reviewer-codex,
  security.
  - r3, foureyes r1/r2 (reject, F1-F3 and two nits) and security r2 (approve, A4-A5): the budget,
    the failure streak and the last end kept in the dispatcher-only `{p}:autopop`, the live count
    from the holder's terminal list, not from agent-writable `{p}:selfrepair`, `{p}:swaps` or
    `{p}:agents` (§3, §4, §5.3, §7); `h` on Now's `pop:<role>` row and the Agents panel listing
    the team's pop roles that are not running (§5.2); an approve verdict starts a role only where
    `auto_pop_on_approve` says so (§3); one profile for the quota and the start; what resets the
    failure stop; an unknown `auto_pop` value refused at load; the installed `roles.toml` named for
    kernel-fence's digest (§5.1).
  - r2, security r1 (reject, A1-A3): the started role drains the triggering entry first, unseen by
    master and from an unproven sender, so each role says whether it may be auto-popped
    (`auto_pop` in `roles.toml`, §5.1), off for deploy, infra and concierge; Q3 names the
    consequence; the triggering entry's id goes to master and Needs you; Q1 states the cost bound.
- Date: 2026-12-08. Author: architect. Base: origin/dev `c0497398`.
- Source: the person's typed validation of A and C, entry `1796751510152-0`, relayed by master as
  task `auto-pop-spec` (cmd `1796751566801-0`):
  - **(A)** a request or a message addressed to a pop-tier role that is not running relaunches it,
    by the dispatcher (the one pane writer; the same pop as master's, audited), except when the quota
    hold or the work-in-progress limit forbids it; then one line in Needs you says so;
  - **(C)** an alert when a request has waited more than 10 minutes for an agent that is not running.
  - Why, in master's words: on 2026-12-08 architect and docs had three requests waiting 5 hours,
    both ended by the dispatcher after finishing (decision 2026-11-13), and nobody popped them.
- Amends, in writing (§8): "a pop comes back through master only" (`roles.toml:8-14`,
  `rolecfg/config.go:160-170`); the self-repair decision (2026-11-09), whose relaunch covers the
  template's tabs only; it widens cleaning-up-agents §5 ("Wake on demand",
  `2026-11-26-cleaning-up-agents-design.md:202-225`) from a parked agent to a retired pop. The
  rule "the dispatcher is the one automated pane writer" (2026-10-10) stands: the dispatcher
  starts a new terminal with the role's own launch command and types the fixed wake line, never
  message text, never into an existing pane.
- Questions for the person: §9, four, French-ready.

## 1. Today (base `c0497398`)

| Fact | Where |
|---|---|
| A role's tier is `boot` or `pop`; `required` is refused on a pop ("a pop comes back through master only") | `rolecfg/config.go:160-170`; `RoleTier :839`, `RolesByTier :854`; `roles.toml:8-14` |
| Boot roles: master, coder, foureyes, sentinel. Pop roles: architect, deploy, security, docs, concierge, ui-grok, ui-kimi, reviewer-codex, infra, coder2 | `roles.toml:210-254`; `:267`, `:277`, `:285`, `:331`, `:351`, `:374`, `:381`, `:390`, `:398`, `:468` |
| A finished pop is ended by the dispatcher: `PopDone` re-judged, pane closed, registration forgotten (`ForgetIfClear`, consumer group kept), master told with a `wake=no` notice | `dispatch/popretire.go:85-152`, `:204-230`; `dispatch/popdone.go:51-121`; `cmd/agentbus/popend.go:28` |
| **A retired and unregistered pop with work addressed to it: nothing happens, nobody is told** | `dispatch/decide.go:235-236` (`d(ActNone, 6, "retired and unregistered: its kept group waits for a respawn")`), via `RetiredForgotten`, `bus/swaplog.go:281` |
| A registered agent with no live pane: the dispatcher waits, then escalates to master once the oldest entry is 10 minutes old | `dispatch/decide.go` rules 6-7; `EscalateAfter`, `dispatch/loop.go:120-131`; `escalate :879-924` |
| Self-repair relaunches a dead agent in a new terminal: template tabs only, verified resume only, budgets, one at a time, fenced begin | `selfrepair/decide.go:159-294`; `bus/selfrepair.go:54-87`; `internal/dispatchsvc/selfrepairchore.go:203-249`; `relaunch/role.go:59` |
| `agentbus pop`: `holder.Host.Start` builds `env ROLES_TOML=… <launcher> <role> <project> [--profile] [--resume]`, checks the role is in the manifest | `cmd/agentbus/pop.go:18-40`; `holder/host.go:153`; `holder/launch.go:37-89` |
| From an agent's terminal a pop goes through the dispatcher's relay, which runs any sender's `pop <role> [--profile]` and **drops `--resume`** (no field in `HostOp`), though the stranded-pop notice tells master to use it | `cmd/agentbus/hostrelay.go:128-136`, `:189`; `bus/hostop.go:63-74`; `dispatch/popretire.go:256-258` |
| **A pop writes no audit line**; a relayed one leaves an `EventHostOp` and a log line | `bus/audit.go:38-47`; `dispatch/hostops.go:128`, `:206-211` |
| Parking: `{p}:park`, `by` self/idle/holder, only `self` has a caller; a parked record does not hold the wake; **no parking by the person exists** | `bus/park.go:24-50`; `cmd/agentbus/park.go:42-75`; `dispatch/parkwake_test.go:65` |
| Holds: pause and suspend (`loop.paused`, `loop.go:1017`; `bus/pause.go:82`; `bus/suspend.go:38`), quota and login (`bus.HeldReason`, `bus/held.go:39`; `dispatch/quota.go:380-470`, `:572-580`). An unregistered pop has no snapshot, so it is never quota-held today | as cited |
| The work-in-progress limit refuses only a first **accept** at the limit (default 2); a send is "queued, never refused" | `bus/requests.go:319-343`; `cmd/agentbus/requests.go:237`, `:250`; `config/keys.go:795` |
| What waits for an agent: `Bus.Obligation` counts pending and unread `{p}:cmd` entries with `target==agent`, `wake~='no'`, within 24 h | `bus/obligation.go:147-261` |
| **Any agent can address any role**: `b.cmd` checks only `ValidName(target)`; with the ACL on, the `agent` user writes `cmd`, `board`, `park` and `hostops` | `bus/stream.go:604-620`; `bus/acl.go:88-89`; `bus/keykinds.go:40-84` |
| Alerts: `cmd-targets` warns on unregistered targets; `agents-lost` covers registered agents only; busmon's "its agent is gone" only for a lost presence; a request is "not accepted" after 30 minutes | `internal/dispatchsvc/healthchecks.go:475-497`; `health/health.go:101`, `:119`; `cmd/busmon/board.go:52-61`; `config/keys.go:274` |

## 2. The rule

The dispatcher's wake decision gets one rule before "retired and unregistered"
(`decide.go:235`) and before "pane gone" (rule 7), for a role that is **pop-tier**:

> A pop-tier role of this project's team, with an obligation (§3), with no live terminal (retired
> and unregistered, or registered with its pane gone), not held by the person (§5), and with no
> hold (§4), is **started** by the dispatcher: a new terminal on the current build, the role's own
> launcher, as `agentbus pop <role>` does. On proof, the wake line is typed once the client is
> ready. Otherwise a Needs you line says why (§6).

- **"This project's team"**: a pop role of the manifest (`RolesByTier(pop)`) that this project may
  run. The holder already refuses a role outside the manifest (`holder/launch.go:37-89`) and the
  concierge outside its host project (`holder/server.go:448-458`); the rule adds nothing to that
  list and starts nothing the holder would refuse.
- **Boot roles** are not this rule's: a dead boot role is self-repair's (`selfrepair/decide.go`).
- **Fresh or resumed.** A retired pop starts **fresh**, as master's `agentbus pop` does today; its
  boot reads its requests and drains (`roles/*.md` On boot). A registered pop with a gone pane and a
  verified session is resumed (`--resume <session>`), as self-repair and cleaning-up §5 do.
- **The same act as master's pop**: `holder.Host.Start` with the role and profile, never a command
  built from an entry; the profile is the role's recorded one or the manifest default, never one
  named in a message.

## 3. What triggers it

**The obligation is the trigger, `Bus.Obligation` unchanged** (`bus/obligation.go:154-261`): an
entry in `{p}:cmd` with `target` the role, `wake` not `no`, newer than 24 h, pending or unread in
the role's consumer group. By type:

| Type | Starts a pop | Why |
|---|---|---|
| `directive`, tracked (a request: `task` set, board `requested`) | yes | the main case (the 5-hour wait) |
| `directive`, untracked | yes | a message to the role, (A)'s "or a message" |
| `challenge` | yes | a review addressed to security, reviewer-codex, docs |
| `reply` | yes | an answer to what the pop asked |
| `verdict` `reject` | yes | its work needs a change |
| `verdict` `approve` | **only for a role with `auto_pop_on_approve = true`** in `roles.toml` (shipped: docs, whose approve means "deliver") | a verdict targets its author and wakes by default (`cmd/agentbus/main.go:618`; `relay.go:309`); for architect an approve means nothing to do, so each would start it only to find nothing and end (foureyes r1 F3: 4 verdicts to architect on one spec within 30 minutes). An approve that does not start a pop stays pending; the next start drains it |
| a report notice (`ReportNotice`, a directive with ref) | yes | `report --to <role>` |
| `escalation`, `blocked`, `complete` | no | addressed to master; never to a pop in practice |
| anything with `wake=no` | no | by definition, nothing is owed |

**Loops it must not make:**
1. **Ended, then popped for a stale entry.** The pop was ended because `PopDone` held: nothing
   waited (`popdone.go:51-121`). So an obligation after its end is new. The rule also ignores an
   entry whose id predates the role's last end: such an entry was the previous episode's. The
   last end is written by the dispatcher's own `popEnd` into `{p}:autopop` (dispatcher-only, §7),
   **not read from `{p}:swaps`**, which agents can write (foureyes r1 F1); a forged later end could
   only suppress a pop, never cause one, but the dispatcher's own record avoids even that. A test sends an entry, ends the pop, and checks no pop.
2. **Ended by the quota.** A quota hold stops the pop (§4); when it lifts, the obligation still
   stands and the pop starts once. No pop is started during the hold, so none is ended by it.
3. **A pop that dies at start** (bad profile, launcher error, login): the proof fails (§7); the
   budget (§4) stops a retry storm; after two failed starts in a row the role is not started again,
   and Needs you says so. **What resets the stop**: a verified registration of the role (its own
   `agentbus status`, verified, with a live terminal in the holder's list), which the begin reads;
   in practice, master's or the person's pop by hand that works.
4. **A pop that finishes without draining** (its turn ends with the entry still pending): it is not
   `PopDone` (something waits), so it is not ended; it is woken as a live agent today. No pop.
5. **Two dispatchers.** The begin is fenced by the lease (§7); one wins.

## 4. Holds and the budget

Nothing is started, and the obligation waits, when:
- the project is paused or suspended (`loop.paused`, `bus/pause.go:82`, `bus/suspend.go:38`);
- **the quota hold**: the provider of the role's profile is held (`hold:<provider>`,
  `bus.HeldReason`, `bus/held.go:39`). The role has no snapshot when retired, so the provider is
  read from **the profile the start would use** (§2: the role's recorded profile, else the
  manifest default), not from a snapshot (today's `heldReason` needs one, `quota.go:572-580`);
- a login hold for that role (`hold-login:<role>`);
- **the work-in-progress limit** (Q1, §9): recommended reading, the number of **pop-tier agents
  live at once** in the project, **counted from the holder's terminal list**
  (`holder.Host.List`, `holder/host.go:169`), not from `{p}:agents` (agent-written), reaches
  `dispatch.auto_pop_live_max` (new setting in
  `config/keys.go`, default 3, `PersonEdit`); a pop then starts when another ends. Today's
  `board.wip_limit` is per agent and refuses only an accept (`bus/requests.go:319-343`): a pop that
  is not running holds no slot of it, so it forbids nothing;
- **the budget**: per role, at most one auto-pop per 10 minutes and 8 per 24 h; two failed proofs
  in a row stop it (§3.3). The counters live in **`{p}:autopop`, dispatcher-only** (§7), and the
  begin counts them there. Not in `{p}:selfrepair` or `{p}:swaps`: neither is on a protected list
  (`aclDispatcherOnly`, `bus/acl.go:55-62`, lacks both) and `ACLAgent` writes every unprotected
  kind (`bus/acl.go:89`), so an agent could reset a budget kept there (foureyes r1 F1).

Each hold is one Needs you line (§6), with the hold's own words and when it lifts if known
(the quota's reset time from the quota record).

## 5. Which roles, and a role the person parked: never popped

### 5.1 Each role says whether it may be auto-popped

**The started role acts on the entry that started it.** Its boot drains every waiting entry
(`roles/*.md` On boot), so a forged entry (`from: master`, self-written) becomes its first
directive, and master is not in the loop; today the same entry waits until master pops the role
and reads it first (security r1, A1). For a reviewer the trigger is the normal case and harmless;
for a role that acts on systems it is not.

So each pop role carries **`auto_pop`** in `roles.toml` (parsed by `rolecfg`, next to `tier`,
`rolecfg/config.go:160-170`; refused on a boot role):

| Value | Meaning |
|---|---|
| `"any"` | any obligation starts it (§3), within the holds and the budget |
| `"off"` | never started by this rule; (C)'s alert and a Needs you line `waits for master's pop` only |
| `"master"` (later) | only a master-only trigger starts it; needs a key only master writes, Q3's option 2, not built here |

Shipped defaults: **`any`** for security, reviewer-codex, docs, architect, coder2, ui-grok, ui-kimi;
**`off`** for deploy, infra (they act on systems) and concierge (the person's own channel). A role
with no value is `off`: a new pop role is never auto-popped until someone writes `any`. An unknown
value (`"Any"`, `"on"`) is **refused when `roles.toml` loads**, like an unknown tier, not read as
`off`: a silent off would hide the intent (security r2, A4). `auto_pop_on_approve` (bool, default
false, §3) sits beside it. The installed `roles.toml` is a launch input that an unfenced same-uid
agent can write today, as every launch input is; kernel-fence's write grants and its digest
cover it, and step 0 names the installed `roles.toml` in that digest's list (security r2, A5).
`roles.toml` is the team's file, changed by a PR or by the person; the dispatcher reads the
installed one (`ROLES_TOML`), never a value from an entry.

**Amended at build (step 0, master 2026-12-08):** the shipped defaults of both keys are compiled
in, by role name: `auto_pop` in `rolecfg.AutoPopDefaults` (every boot role and a pop role without
an entry are `off`), `auto_pop_on_approve` in `rolecfg.AutoPopOnApproveDefaults` (docs `true`,
every other role and every boot role `false`); `roles.toml`'s keys only override them. Every launch parses the main
checkout's `roles.toml` with the installed agentbus, whose loader refuses a key it does not
know, so `roles.toml` takes the key only after a release that reads it is installed (step 0b,
optional). A test fails when a pop role of the shipped `roles.toml` has no `auto_pop` entry, and checks
both keys' values for every role.

### 5.2 The person's hold

**Untrusted senders** (master's requirement): any agent can address any role (`bus/stream.go:604-620`,
`bus/acl.go:88-89`), and `from` is written by the sender. So nothing in an entry decides whether a
role may be started: **only the person's hold does**, and the budget bounds what an agent can cause.

- **The person's pop hold** is new: `{p}:pophold`, a hash `role → {at, note}`, added to
  `aclPersonOnly` (`bus/acl.go:51`): written by busmon's ACL user and admin only, so no agent,
  master or service can clear it. The act, in busmon:
  - a retired pop has no registration (`ForgetIfClear` deletes it, `forgetclear.go:70-76`), so the
    **Agents panel lists the team's pop roles that are not running**, folded under `not running
    (n)`, one row each with its `auto_pop` value and its hold, so a role can be held before work
    arrives (foureyes r1 F2);
  - `h` on such a row, on a running pop's row, or on Now's `pop:<role>` row (§6),  holds or releases it (`H` is History everywhere, `keys.go:324`; `h` has no binding in
    `keys.go`), after `y`, refused when an agent runs busmon (`agentcaller.Refuse`,
  `cmd/busmon/merge_keys.go:61-69`). The dispatcher reads it before every start, inside the fenced
  begin (§7), so a hold written a moment before wins.
- **A self-parked agent** (`{p}:park`, `by=self`) is cleaning-up §5's case, still waiting for the
  person's Q7 there. This spec's start path is the same act; Q2 (§9) asks whether the person's A
  here also answers that Q7 with its (A). Until then, a self-parked agent is not started by this
  rule: the park record is agent-writable (`bus/keykinds.go:46`), so it can block, never
  authorise.

Authority table (the grant: "the dispatcher may start a pop role"):

| Who could cause it | Input that names or proves it | Who can write that input | Holds under ACL users | Holds in a sandbox |
|---|---|---|---|---|
| the person | a message from busmon, or none: releasing the hold | busmon (`{p}:cmd`); busmon and admin (`{p}:pophold`) | yes | yes |
| master | a request or message to the role | master's user | yes | n/a |
| any agent (coder, a reviewer, a pop) | a `{p}:cmd` entry with `target=<role>`, `from` self-written | every agent user (`bus/acl.go:88-89`) | **yes, by design**: it starts a role the person has not held, within the budget and holds | yes |
| any agent, against a held role | the same entry | the same | **no start**: `{p}:pophold` is person-only, read in the fenced begin | yes |
| any agent, against an `auto_pop = "off"` role (deploy, infra, concierge) | the same entry | the same | **no start**: alert and Needs you only (§5.1); `roles.toml` is not on the bus | yes |
| any agent naming a profile or a command | an entry's text | every agent user | **never used**: the start reads the role's profile from the manifest or its record | yes |
| the dispatcher | its lease token | the dispatcher service's user (`aclDispatcherOnly`) | yes | n/a |
| any agent, resetting the budget, the failure streak or the last end | `{p}:autopop` | the dispatcher's user only (`aclDispatcherOnly`) | **refused** | yes |
| any agent, faking the live count | the holder's terminal list (`holder.Host.List`) | the holder, over its socket; not on the bus | **not reachable from the bus**; an unfenced same-uid agent reaching the socket is kernel-fence's | partly |

What an agent can cause, at worst: starting pop roles the person has not held, each at most 8
times a day, at most `auto_pop_live_max` at once, none during a quota hold. That is what master can
do today by `agentbus pop`, and less than an agent can do through the relay (any sender's pop, no
budget, `cmd/agentbus/hostrun.go:42-58`; out of this spec's scope, named in §8).

## 6. What the person sees

**Needs you, one line per role that waits and cannot start** (row `pop:<role>`, busmon-future §4.2):

```
◆ architect not started: 3 requests wait · quota hold until 14:00        → enter chat master
◆ docs held by you: 1 request waits                                       → h release
◆ security did not start twice (login expired) · 2 waits                  → enter chat master
```

Built in `nowOf` from facts busmon already reads: the board (requests), the agents' snapshots, a
`{p}:autopop` record per role that the dispatcher writes when it declines or fails a start (state,
reason, since, waiting count; `aclDispatcherOnly`). No new poll: `{p}:autopop` is read with the
board.

**(C) the 10-minute alert.** A new health check, `pop-waiting` (dispatcher-side, catalogue in
`health/health.go`): warn when a tracked request has waited more than 10 minutes (`requested`,
not accepted) for a role with no live terminal; the detail names the role, the count and the
reason it was not started. Its rank puts it in busmon's alert line (busmon-future §3) and wakes
master (`Handler: "master"`). It replaces, for a pop role, today's silent case
(`decide.go:235-236`); the registered-no-pane escalation at 10 minutes (`loop.go:120-131`) stays
for boot roles.

## 7. The act, fenced and audited

1. **Begin**, one Lua script (`bus.BeginAutoPop`), like `beginSelfRepair` (`bus/selfrepair.go:54-74`):
   `GET lease == token`; the role is not in `{p}:pophold`; no `swap:<role>` intent (`SET NX PX`);
   the budget counters and the failure streak in `{p}:autopop` allow it; the live-pop count,
   passed in from the holder's list read just before, is under the limit; then `XADD {p}:swaps` `kind=auto-pop`, role, profile, the triggering entry's id and
   type (not its text), and the counters. Any refusal writes `{p}:autopop` instead.
2. **Start**: `holder.Host.Start` for the role on the current build (`holder/host.go:153`),
   `--resume <session>` only when the role is registered with a verified session.
3. **Proof**: self-repair's (`selfrepairact.go:272-294`): a new pid registers in a new terminal
   within 60 reads. Then the wake line is typed once the client is ready (rule 8 of `Decide`).
4. **End**: `SwapRelaunched` or `SwapFailed` in `{p}:swaps`; the intent released.
5. **Audit**: a new `bus.AuditActions` entry `auto-pop` (`bus/audit.go:38-47`): role, profile,
   trigger id and type, the sender as written (marked unverified), outcome. And a `wake=no` notice
   to master naming the **triggering entry's id**, so master can read what the role is acting on:
   `auto-pop: architect started for <entry id> (request <task>, from coder, unverified)`. busmon's
   Needs you row for a started pop is not shown (it runs), but the notice is in master's line and
   Activity (security r1, A2).

## 8. Decisions this amends, and what it leaves

- "A pop comes back through master only" (`roles.toml:8-14`, `rolecfg/config.go:160-170`'s message):
  now "through master, or the dispatcher's auto-pop when work waits and the person has not held
  it". The `required` refusal on a pop stays.
- The self-repair decision (2026-11-09): its relaunch covers the template's tabs; auto-pop adds a
  pop role's start in a new terminal, the same kind of act inside the same exception.
- The dispatcher-ends-done-pop decision (2026-11-13) is the other half: it ends a pop when nothing
  waits; this starts one when something does. A decision note records both (step 4).
- **Left out, found on the way**: the host relay runs any sender's `pop <role>` with no budget and
  no audit (`hostrun.go:42-58`), and drops `--resume` (`hostop.go:63-74`, while `popretire.go:256-258`
  tells master to use it). Two separate tasks, proposed to master.

## 9. Questions for the person

**Q1, la limite de travail en cours.** La limite actuelle (`board.wip_limit`, 2) compte les demandes
qu'un agent accepte ; un agent arrêté n'en tient aucune, donc elle n'empêche jamais un lancement.
Que veux-tu dire par « la limite » ?
1. Un nombre de pops actifs en même temps par projet, réglable (`dispatch.auto_pop_live_max`,
   3 par défaut) ; au-delà, la ligne Needs you attend qu'un pop se termine (recommandé)
2. Pas de limite en plus : seuls le quota, la pause et ton blocage arrêtent un lancement ;
   alors rien ne borne le nombre de pops actifs en même temps (jusqu'à 8 lancements par rôle et
   par jour, sur 7 rôles « any »), sauf le blocage de quota
3. Autre

**Q2, les agents parqués par eux-mêmes.** La spec « cleaning-up-agents » attend ta réponse Q7
(relancer un agent parqué quand du travail l'attend). C'est le même geste.
1. Ton « A » ici répond aussi à Q7 : un agent parqué par lui-même est relancé de la même façon,
   avec sa session (recommandé)
2. Non : seuls les pops arrêtés sont relancés ; un agent parqué reste à master
3. Autre

**Q3, qui peut déclencher un lancement.** N'importe quel agent peut écrire à n'importe quel rôle, et
rien ne prouve l'expéditeur. Le rôle lancé lit d'abord le message qui l'a lancé, sans que master
l'ait vu. Une revue demandée par coder à security ou reviewer-codex est le cas le plus courant, et
sans risque ; deploy et infra agissent sur des systèmes.
1. Par rôle : les relecteurs, docs, architect, coder2 et ui-* se lancent sur tout message ;
   deploy, infra et concierge jamais (alerte et ligne Needs you seulement, master les lance) ;
   toujours dans le budget, hors blocage de quota et sauf si tu l'as bloqué (touche `h`)
   (recommandé)
2. Tout message lance tout rôle pop, deploy et infra compris
3. Seuls master et toi lancent un pop ; un message d'agent donne seulement l'alerte (il faudrait une
   clé réservée à master, à construire)
4. Autre

**Q4, le budget.** Par rôle : au plus un lancement automatique toutes les 10 minutes, 8 par 24 h,
arrêt après 2 échecs de suite (puis seulement à la main).
1. Ces valeurs, fixes (recommandé)
2. Les rendre réglables dans les paramètres
3. Autre

## 10. Build steps (small PRs into `dev`), tests on the disposable broker

Every Redis test uses `AGENTBUS_TEST_REDIS_URL` (an isolated broker, never the production one).

0. **rolecfg**: `auto_pop` (`any` | `off`; an unknown value refused at load) and
   `auto_pop_on_approve`, refused on a boot role, the shipped defaults in
   `roles.toml` (§5.1), with a `rolecfg` test that loads the shipped `roles.toml` and checks each
   pop role's value, and the suite run once with `AGENTBUS_RELEASE_GATE=1` (an update from the
   previous release must still read this `roles.toml`).
1. **bus**: `BeginAutoPop` (fenced), `{p}:pophold` (person-only) and `{p}:autopop`
   (dispatcher-only) in the ACL lists, with `aclsync_contract_test.go`; the `auto-pop` audit
   action. Tests: a stale lease refuses; a held role refuses even when the hold is written between
   the decision and the begin; an `off` role is refused in the begin; the budget refuses the ninth start in 24 h and the second within 10
   minutes; the agent ACL user cannot write `pophold` or `autopop`.
2. **dispatch**: the rule in `Decide` before `decide.go:235`, the provider from the manifest for a
   retired role, the start and proof through self-repair's act, the `{p}:autopop` record on a
   refusal. Tests (fake holder): a request to retired architect starts it once and types the wake
   line after proof; an entry older than the last end starts nothing; a quota hold starts nothing
   and the lift starts it once; two failed proofs stop it; a boot role is never started by this
   rule; an entry naming a profile is ignored.
3. **health and busmon**: `pop-waiting`, the Needs you `pop:<role>` row, `h` on the Agents panel's rows and on Now's `pop:<role>` row, the
   Agents panel's `not running (n)` group of the team's pop roles (key tests: `TestFooterMatchesBindings`, `TestHelpListsEveryBinding`, `keys_test.go:8`, `:95`),
   refused in an agent's busmon.
4. **docs**: the decision note (auto-pop, amending the three named), `roles.toml`'s header text,
   the master skill's "pop" section, an operator-notes fragment.
