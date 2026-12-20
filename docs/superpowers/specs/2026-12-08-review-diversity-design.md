# Review diversity: a reviewer of another model family, a second review on declared risk, re-review by delta (review-diversity)

- Status: design note r3, not built. Subject `review-diversity-spec`. Gate: foureyes,
  reviewer-codex, security.
- Date: 2026-12-08. Author: architect. Base: origin/dev `c0497398`.
- Source: the person's typed message `1796738779700-0`, relayed by master as task
  `review-diversity-spec` (cmd `1796738803741-0`), pointing to their brief
  `/data/projects/agent-bus-monitor-doc/directive-master-gentle-ideas.md` (read in full), drawn from
  an evaluation of two MIT projects at `/data/AI-Docs/`: **ideas only, nothing vendored, none of
  their names reused**. This note covers the brief's sections **1, 2, 4 and 5**. Section 3 (role
  template text) goes to the role files as text, one commit per template; section 6 already exists
  (§1, last row).
- **The approval rule is the person's** ("both reviewers, the person's rule of 2026-11-17",
  `skills/agent-bus-master/SKILL.md:957-962`): this note does not
  lower it. Going from two approvals to one on a task without risk is put to the person as Q1
  (§8), with the evidence, recommended option first.
- r2, foureyes r1 (F1-F3 and the delta nit) and security r1 (R1-R5): `reviews` names a kind, so
  ui-* never review code and a Claude author gets reviewer-codex (§2); only master writes a risk
  mark, the architect proposes one (§3.1); risk turns the small exception and the emergency off
  (§3.2); the family is declared, and Q1's option 2 needs it from the holder first (§2, §6, Q1);
  `RequiredApprovals` fails closed; the delta leaves out the base's changes (§4.1); a weakness
  the candidate makes reachable is the candidate's (§4.2); three web requirements (§5).
- r3, reviewer-codex r2: the third approval on a risky subject has a named reviewer: any
  `reviews = "code"` or `"security"` role not yet approving, so security on the shipped manifest;
  when none is available the row says so and goes to master (§3.2).
- Questions for the person: §8, three, French-ready.

## 1. Today (base `c0497398`)

| Fact | Where |
|---|---|
| **A merge needs two current independent approvers**, hard-coded; no setting names a reviewer | `mergequeue/readiness.go:59-61`, `:96-97` (`len(it.Approvers) < 2` blocks) |
| An approver counts when its latest conclusive verdict is an approve, it is not the author, and it names the head | `bus/approvers.go:9-24` (`CurrentApprovers`) |
| `deliver`'s proof: the roll-up APPROVED at H, then two current approvers, else refused unless the single-approval exception applies | `cmd/agentbus/deliver.go:347-408`, `:385-398` |
| The exception: `delivery.single_approval = small` (default off), small (150 lines, 5 files), not under `never_small` paths, no open reject, and the approver's provider differs from the author's unless `same_provider_ok` | `cmd/agentbus/deliversingle.go:52-96`; `deliversmall.go:21-43`; `config/keys.go:829-840` (PersonOnly) |
| Security is advisory: no gate names it | `skills/agent-bus-master/SKILL.md:21-24`; `skills/agent-bus-security/SKILL.md:61` |
| **Reviewers are assigned by master by hand** (`agentbus challenge <reviewer> --subject <s>`); only missions assign one from a declared field | `SKILL.md:891-894`; `mission/model.go:21-78`, `mission/conductor.go:585-598` |
| `agentbus roles reviewers` lists other-provider candidates and decides nothing ("master asks the person") | `cmd/agentbus/reviewers.go:47-68`; `SKILL.md:218-235` |
| **The shipped profiles put coder, coder2 and foureyes on the same provider** (anthropic, opus); reviewer-codex is openai; security anthropic; ui-kimi moonshot; ui-grok xai; `agy-review` (google) exists, unused | `roles.toml:32-35`, `:126-129`, `:141-144`, `:228-245`, `:283-284`, `:372-389`, `:466-467` |
| The family key in practice is the **provider**: snapshots carry `Provider` (from `AGENT_BUS_PROVIDER`, else from the client); `Family` exists only in the model table, for a provider serving another maker's model | `bus/stream.go:107-146`; `models/models.go:41`, `models/readers.go:276-279` |
| **Every verdict already records `AuthorProvider` and `ReviewerProvider`**; read only to say "same provider" (busmon's 7-day warning) | `bus/stream.go:186-190`; `cmd/agentbus/main.go:609-613`; `verdicts.go:161-171`; `bus/relay.go:292-294`; `cmd/busmon/delivery.go:27-41`, `:104-110` |
| An agent snapshot has no profile field; `roles doctor` resolves it | `bus/stream.go:107-112`; `modelcheck/doctor.go:28-36`, `:184-199` |
| Stale approvals: `OlderApprovals` + `judgeOlder` say `stale` (the approved head is an ancestor of the PR head, or dropped as superseded), `rewritten` (not an ancestor), `older` (git could not say); the row is blocked; **nothing re-challenges, there is no delta review** | `mergequeue/older.go:16-120`; `internal/dispatchsvc/mergequeuechore.go:615-677`, `:490-491`; `readiness.go:94-95`; `SKILL.md:1000-1001` |
| **No risk field** on a plan task, a board entry or a request | `plan/plan.go:66-90`; `bus/board.go:26-32`; `bus/requests.go:18` |
| Loop caps: CI (`ci.max_handoffs` 3), conflicts (`conflict.max_handoffs` 3), missions (`max_attempts` 3); **no cap on request-changes rounds of a PR** | `config/keys.go:562-577`; `mergequeue/ciloop.go:29`, `:247`; `mission/state.go:67-71` |
| The verdict ledger is an unprotected record: the `agent` user writes it (`+@all -@dangerous`, XDEL included) | `bus/keykinds.go:41`; `bus/acl.go:75`, `:88-89` |
| `agentbus web` does not exist; no spec of its own; mentioned by remote-approvals and concierge; no doc names CSRF, `Sec-Fetch-Site` or `Origin`; notifications send no agent free text by default and never answer options | `2026-11-25-remote-approvals-design.md:4`, `:96-104`; `2026-11-27-concierge-design.md:500`, `:559`; `2026-11-03-notifications-design.md:137-148` |
| The brief's §6 exists: `agentbus mem new` warns on a similar title, never refuses | `cmd/agentbus/mem.go:98-115`; `memory/similar.go:44-90` |

**The evidence on one approval against two** (the governance evaluation, `docs/evaluations/governance-2026-12.md`,
read on `116b42a6`, 2026-12-05):
- 451 PRs merged into `dev` in 19 days; on **178 (39%)** a reviewer rejected a head the other had
  approved, and the author pushed a new head: **253 rejects** (reviewer-codex 184, foureyes 67,
  security 2). A one-approval rule keeping the approver would have written none of them.
- **Whether those 253 were defects or noise is not measured**: grading them (or a random 60) is
  the evaluation's first follow-up (§4 there), on the person's agenda after the release (their
  typed entry `1796488386805-0`, 2026-12-05), not started.
- Four defects reached `dev` despite two approvals, each a test broken by crossing PRs or a stale
  golden, each fixed the same day.
- Cost: median 2 rounds and 1.9 h per PR; 66% need more than one round.

## 2. The first reviewer is of another family

**The family is the provider** (`anthropic`, `openai`, `moonshot`, `xai`, `google`), as the
verdicts already record it (§1). A model served by another provider (agy) uses the model table's
`Family` when set (`models/models.go:41`).

**Assignment**, at the moment master challenges (the brief: "at assignment time, after any swap"):
- A new command, `agentbus review pick <subject> --author <agent>`, prints the reviewer to
  challenge and why. It decides from facts, and master still sends the challenge (it writes
  nothing). Order:
  1. the author's family: the author's **current** snapshot `Provider` (after any `swap`);
  2. candidates: the team's **code** reviewer roles: a new manifest field `reviews` names what a
     role reviews, `"code"` (shipped on foureyes and reviewer-codex), `"security"` (security) or
     `"design"` (ui-kimi, ui-grok: read-only design reviewers, never picked for a code PR); each
     with the provider of its **current** profile (a running agent's snapshot; a stopped one's
     recorded or default profile, as `roles doctor` resolves it, `doctor.go:184-199`);
  3. available: running, or startable by auto-pop (`auto_pop = "any"`, auto-pop spec §5.1), and
     its provider not quota-held (`bus.HeldReason`, `bus/held.go:39`);
  4. the first available candidate of **another family**, in the manifest's order of the
     `reviews = "code"` roles (foureyes, `roles.toml:244`, then reviewer-codex, `:388`); else the first available of the same family, printed with
     `same-model review: no reviewer of another family is available (<why each is not>)`.
- The master skill's review step (`SKILL.md:891-894`) says: run `review pick`, challenge who it
  names. The existing rule that master asks the person before switching a role's profile
  (`SKILL.md:218-235`) is unchanged: `pick` chooses among running or startable roles, it never
  swaps one.
- **Not a block** (the brief): no review is refused for being same-family.

**Shown**: the merge queue row of a PR with no current code approver (a role with
`reviews = "code"`) of another family than the author's carries `same-model review`, in
`agentbus merge-queue` and busmon's Needs you merge row. A security or design approve of another
family does not clear it (the person, `1797237803355-0`); with `roles.toml` unread, none does. It is
computed from the verdicts' `AuthorProvider`/`ReviewerProvider` at the head (no new record), as the
7-day warning already does (`cmd/busmon/delivery.go:27-41`).

**The shipped default changes**: with coder and foureyes both on opus, a coder PR skips foureyes
(same family) and gets reviewer-codex first; foureyes stays the second reviewer while two approvals
are required (Q1). A Codex author gets foureyes. No profile is switched by this note.

**The family is declared, not proven** (security r1): the snapshot's `Provider` comes from
`AGENT_BUS_PROVIDER` in the agent's own environment, and the verdict's providers are written into
the agent-writable ledger (`cmd/agentbus/main.go:609-613`). That is enough for advice (`pick`) and
display (`same-model review`), and it is what the existing `single_approval` exception already
rests on (`deliversingle.go:52-96`). It is **not** enough to let one approval merge: before Q1's
option 2 can be built, the family used by the gate comes from what the holder launched: the
role's `roles.toml` profile in the holder's terminal record (today the record keeps only the
client, `termhost/host.go:39-41`; the start request carries the profile, `holder/host.go:25`), not
from the agent's environment.

## 3. A second review only on declared risk

### 3.1 The risk mark

A subject carries **risk** when any of these is recorded, with its reason:
- master marks it: `agentbus request send … --risk <reason>` or `agentbus risk mark <subject>
  <reason>`; both write `{p}:risk` directly, and Redis refuses that write to any user but master's
  and the dispatcher's. The architect does not write a mark: its spec or its report proposes one
  (`Risk: <reason>`), and master marks it (foureyes F2, security R2);
- the first reviewer raises it: `agentbus verdict … --risk <reason>` (a new verdict field; allowed
  on an approve or a reject).

The brief's reasons, as a closed list with one free word: `data` (data, migrations), `security`
(security, auth, secrets), `contract` (bus keys, wire formats, public CLI flags), `concurrency`,
`delivery` (delivery, merge queue, update paths), `untested` (no test would catch a regression),
plus `other:<word>`. **Diff size and file count are never a reason** (the brief).

**Where it is kept: `{p}:risk`**, a hash `subject → {reason, by, at}`, writable by master and the
dispatcher only (added beside `missionops`, which master also writes, `bus/acl.go:55-62`). A
reviewer's `--risk` is a verdict field (the ledger is agent-writable, §1); the dispatcher's merge
queue pass copies it into `{p}:risk` on the next pass, after which no agent can remove it. A mark
is never removed by an agent; master removes one with `agentbus risk clear <subject> --reason`
(audited). Authority table, §6.

### 3.2 What it requires

| | Without risk | With risk |
|---|---|---|
| approvals at the head | the base count, **2 today** (Q1 asks whether it may become 1) | base + 1 |
| the extra reviewer | — | a **distinct reviewer identity** (`CurrentApprovers` counts each reviewer once, `bus/approvers.go:9-25`) from the roles with `reviews = "code"` or `"security"`, not the author and not already approving; a third family first when one exists, then another family than the author's, then any; `review pick --second` names it |
| security | advisory, as today | **eligible as the extra approval**: its approve counts like any reviewer's (it already does, `CurrentApprovers` reads every identity); with a `security` reason it is picked first for that slot |
| `delivery.single_approval = small` | as today | **off**: a risky subject never delivers on one approval, however small (foureyes F3) |
| `deliver --single-approval <reason>` (emergency) | as today, traced | **refused**; master clears the mark first (`risk clear`, audited, with a reason), so the emergency leaves two traces |

With the shipped manifest there is no third family: the code reviewers are anthropic and openai.
A Claude author's risky PR needs **three** approvals at the head: reviewer-codex, foureyes, then
security (shown `same-model review`); a Codex author's: foureyes, reviewer-codex, then security.
When no eligible identity is available (all approving already, quota-held, or not startable),
`pick --second` prints `no third reviewer: <why each is not>`, and the merge queue row is blocked
`risk: needs a third reviewer, none available` with one directive to master (who asks the person,
or clears the mark with a reason). A third family is a role the person adds (the `agy-review`
profile, google, exists in `roles.toml` with no role on it), not something `pick` creates.

**Enforced in two places, with one function**: `mergequeue/readiness.go:96-97` and
`cmd/agentbus/deliver.go:385-398` both call `bus.RequiredApprovals(subject) (n int, why string)`,
which reads `{p}:risk` and the base. It **fails closed**: a read error of `{p}:risk` or of the
base gives base + 1 and the reason `risk unknown: <error>`, never the base (security R3). Approvals stay bound to the exact head (`CurrentApprovers`,
`v.Head == h`); a second review on an older head counts for nothing, as today
(`mergequeue/older.go`).

The base count is a setting, **`review.base_approvals`** (`config/keys.go`, PersonOnly, values 1 or
2, **default 2**). It changes only on the person's own edit (PersonOnly), and Q1 decides whether 1
is offered at all. With base 1 and no risk, the single approver must be of another family than
the author's unless `same_provider_ok` (§1) says otherwise: the existing exception's rule, kept.

## 4. Re-review by delta, findings caused by the candidate, a bounded loop

### 4.1 Incremental re-review

When the merge queue judges an approval **stale** (`judgeOlder`: the approved head is an ancestor of
the PR's head, `mergequeuechore.go:667-676`), the re-review is of the delta:
- `agentbus review delta <subject>` prints what changed in the PR between the two heads, from the
  queue's blocked row (`OlderApprovalRow`, `older.go:95-101`): when no commit of the base came in
  between, `git diff <approvedHead>..<head>`; when the author merged or rebased onto a newer base,
  the interdiff of the two PR diffs (`git diff <mb1> <approvedHead>` against `git diff <mb2>
  <head>`, `mb` the merge base with the base branch), so the base's own changes are not shown as
  the author's; files changed only by the base are listed apart, `from <base>, not re-reviewed`
  (foureyes nit);
- master's re-challenge (`SKILL.md:1000-1001`) carries the range: `review <s> at <head>: delta
  <approved8>..<head8>; full PR on demand`;
- the verdict binds the **new head**, full SHA, as every verdict does; a delta review is not a
  weaker approval, it is a review whose scope the challenge names;
- **rewritten** (not an ancestor) or **older** (git could not say): a full review, as today.

### 4.2 Only findings caused by the candidate block

The reviewers' skills (foureyes, reviewer-codex, security) gain one rule: a finding that exists on
the base branch already (the reviewer checks it at `merge-base`) is **not a reject**: it is filed
with `agentbus idea add` (or a plan entry through master) and named in the verdict as
`pre-existing: <idea id>`. **Except** when the candidate makes it reachable, or wider (a new
caller of a weak function, a new input reaching an old sink, a check removed upstream): that
finding is the candidate's and blocks (security R5). The reviewer reads intent from the spec by reference and treats the PR
text and the author's "verified" claims as claims to check (the brief §5). Text only; no code.

### 4.3 At most two request-changes rounds

The merge queue counts, per subject, the **reject rounds**: distinct heads with at least one reject,
from the ledger (the same join as the evaluation's rounds, governance §6). At the third, the row is
blocked `review loop: 3 rounds of changes, to master`, and master gets one directive with the open
findings' verdict ids, as the CI loop hands off at its cap (`mergequeue/ciloop.go:247`). A setting,
`review.max_change_rounds` (default 2, PersonEdit), beside `ci.max_handoffs`. Master then decides
(a call with the author, a split, the person); the loop does not close the PR.

The count comes from the agent-writable ledger: an agent could delete rejects to stay under the cap.
That only removes a stop; it never makes a PR mergeable, since approvals are counted at the head.

## 5. `agentbus web`: requirements to carry, nothing built here

No `agentbus web` spec exists, and none of the brief's points is written anywhere (§1). They are
recorded here as requirements for that spec, when it is written:
- **CSRF without tokens**: a state-changing request is a `POST` with `Content-Type:
  application/json` only; no CORS headers are sent; a request with `Sec-Fetch-Site: cross-site`
  or an `Origin` other than the server's own is refused;
- **push messages carry a title and a state**, never conversation content: already the
  notifications rule (`notify.detail = summary`, `2026-11-03-notifications-design.md:137-148`);
- **ntfy action buttons** (Approve, Deny) only for approvals that are not typed-yes ones: a tap is
  not `typed=yes`; a merge, a drain, an install, a retro or a promotion yes is never a button. No
  button exists today (`notify/` has none). A button's URL carries a single-use token, short-lived
  and bound to the ask id: a topic is readable by whoever knows its name, so the URL is no secret;
- **a `Host` header allowlist** (the server's own names), against DNS rebinding of a localhost
  server;
- **authentication on every request** (the tailnet identity, or a session), not only on the
  state-changing ones (security R4).

## 6. Authority table (the grant: "this PR may merge with the approvals it has")

| Who could match | Input that names or proves it | Who can write it | Holds under ACL users | Holds in a sandbox |
|---|---|---|---|---|
| a reviewer approving | a verdict at the head in `{p}:verdicts` | every agent user (unprotected, §1) | **as today**: approvals are as strong as the ledger; this note adds no new trust in it | as today |
| the author, lowering the requirement by clearing a risk mark | `{p}:risk` | master and the dispatcher only | yes: refused to the agent user | yes |
| the author, deleting a reviewer's `--risk` verdict before the pass copies it | the ledger entry (XDEL) | every agent user | **residual**, the same as forging an approval in the ledger today; the window is one merge-queue pass | — |
| the author, choosing a same-family reviewer | the challenge master sends | master | yes: `review pick` advises master, the row shows `same-model review` | — |
| the author or a reviewer, claiming another family | the snapshot's `Provider` (the agent's env), the verdict's providers (the ledger) | the agent itself | **only as advice and display**; a gate that lowers the count on it (Q1 option 2) waits for the holder's launch record (§2) | — |
| the architect, marking risk | its spec or report | the architect | not a mark: master writes `{p}:risk` | yes |
| the author, under a risk mark, using the small exception or the emergency | `delivery.single_approval`, `--single-approval` | the person (setting), master (flag) | refused while `{p}:risk` names the subject (§3.2) | yes |
| any reader, when `{p}:risk` cannot be read | the read's error | — | fails closed: base + 1 | yes |
| the person, lowering the base to 1 | `review.base_approvals` in `config.toml` | the person (PersonOnly) | yes | yes |
| anyone, via a stale approval | a verdict on an older head | — | refused: `v.Head == h` | yes |

## 7. Build steps (small PRs into `dev`)

1. **`agentbus review pick`** and the manifest's `reviews` kind; the `same-model review` mark in
   the merge queue row and busmon. Tests, on the shipped `roles.toml`: a Claude author gets
   reviewer-codex, never ui-grok or ui-kimi; a Codex author gets foureyes; `--second` on a risky
   subject with reviewer-codex and foureyes approving names security, and with security
   quota-held prints `no third reviewer` (the row blocked, master told); reviewer-codex quota-held gives foureyes with the same-model line; after a `swap` of
   foureyes to `codex-review`, a Claude author can get foureyes.
2. **Risk**: `--risk` on `request send` and `verdict`, `agentbus risk mark|clear`, `{p}:risk` in the
   ACL lists (with `aclsync_contract_test.go`), the pass that copies a verdict's risk, and
   `bus.RequiredApprovals` used by readiness and deliver, `review.base_approvals` (default 2).
   Tests (disposable broker): a risky subject with two approvals is not ready, with three is; the
   agent user cannot `HSET` or `HDEL {p}:risk` (so an architect's or coder's `request send --risk`
   fails with the ACL's refusal); a risky small subject is refused under
   `single_approval = small`, and `--single-approval` is refused on it; a `{p}:risk` read error
   gives base + 1; base 2 without risk behaves exactly as today (the existing readiness and deliver
   tests unchanged).
3. **Delta re-review**: `agentbus review delta`, the master skill's re-challenge text. Test: a
   stale row prints the ancestor range; a rewritten row prints `full review`.
4. **The round cap**: the count, the block, the hand-off to master, `review.max_change_rounds`.
5. **Text only**: the reviewers' skills (§4.2), the master skill (§2, §3), the brief's §3 rules in
   the role templates, one commit per template.

## 8. Questions for the person

**Q1, une seule approbation sur une tâche sans risque ?** Aujourd'hui, toute PR demande deux
approbations (ta règle du 17/11). La note propose un relecteur d'une autre famille de modèle et un
relecteur de plus sur les tâches à risque. Passer à **une** approbation sans risque affaiblit la
règle. Les faits : en 19 jours, sur 451 PR, le second relecteur a rejeté 253 fois une version que
le premier avait approuvée (39 % des PR) ; on ne sait pas encore si c'étaient des défauts ou du
bruit, car ces 253 rejets ne sont pas notés (tâche prévue après la release) ; 4 défauts sont passés
malgré deux approbations.
1. Garder deux approbations partout pour l'instant ; noter d'abord les rejets (échantillon de 60),
   puis décider avec ces chiffres. Le risque ajoute un troisième relecteur (recommandé)
2. Une approbation sans risque, d'une autre famille de modèle ; deux avec risque. Attention : la
   famille est aujourd'hui déclarée par l'agent, pas prouvée ; il faudrait d'abord la lire dans ce
   que le holder a lancé (une étape de plus)
3. Une approbation sans risque seulement pour les petites PR (le réglage existant
   `delivery.single_approval = small`), deux sinon
4. Autre

**Q2, qui marque le risque ?** La note : master le marque sur la tâche (l'architecte le propose
dans sa spec), et le premier relecteur peut le relever ; une fois noté, seul master l'enlève, avec
une raison. Sur une tâche à risque, l'exception « petite PR » et l'approbation unique d'urgence
sont refusées.
1. Comme proposé (recommandé)
2. Aussi l'auteur (le codeur) peut le marquer
3. Autre

**Q3, le nombre de tours de corrections.** Au troisième tour de « changements demandés » sur la
même PR, elle va à master avec les remarques ouvertes.
1. Deux tours, puis master (recommandé, comme la boucle CI)
2. Trois tours
3. Autre
