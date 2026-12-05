# Retro approval by two peers, and lessons that outlive the project (retro-peer-approval)

- Status: design note r1, for review under subject `retro-peer-approval-spec` (foureyes,
  reviewer-codex, security). Not built.
- Date: 2026-12-05. Author: architect. Base: origin/dev `81446938`.
- Source: the person's typed directive `1796463643648-0`, relayed by master as task
  `retro-peer-approval-spec` (cmd `1796463658940-0`).
- Extends: the self-improving loop (`2026-11-24-self-improving-loop-design.md`, "the retro spec"
  below). Leans on: reviewer-acl-user (`2026-11-30-reviewer-acl-user-design.md`, the relay),
  merge-ready (`2026-11-29-merge-ready-design.md`, the person-only proof key).

## 1. The need, in the person's words

The person answers every retro proposal by hand, and about 9 in 10 answers are "yes". Lessons
also stay in the project's repository, so a new project starts without them. The directive asks
for four things:

1. **Peer approval** of ordinary rules by two reviewers of different model families, never the
   proposer. Both approve: applied, one commit per rule, the person told in Activity, no prompt.
   Rejected: logged with its reason, not proposed again without new evidence. Split: the person.
2. **Always the person** (typed yes kept) for a rule that removes or weakens a rule; touches
   security, secrets, ACL, merge or deliver policy, or review and approval rules (this mechanism
   included); edits `AGENTS.md` or master's role; or runs past about three sentences.
3. **Project or general.** A general rule, once applied, is proposed to agent-bus's own role
   templates, rewritten project-neutral, under the same peer approval.
4. **A safety net:** a weekly digest in Activity, `agentbus retro revert <id>` in one commit, and
   `retro.approval = owner|peers` (default `peers`).

Acceptance (the person's): a test retro with two approvals is committed without a prompt to the
person; a security-tagged one prompts the person; a general rule appears in the templates and in
a fresh `agentbus init` project.

## 2. What exists on dev today

Read from `origin/dev` `81446938`:

- **Filing.** `agentbus retro propose <task> --file <retro.md>` (`cmd/agentbus/retropropose.go`)
  checks the table and stores `{p}:retros` `<task>` (`bus.RetroRecord`, `bus/retros.go`). Each
  row has: `lesson`, `evidence` (bus ids that must exist), `destination` (skill, context, new
  skill), `file`, `change`, and `blob` (the target's git blob on the base, or `absent`). At most
  3 rows; `retro.max_per_day` (3).
- **`change` is prose,** not text. docs writes the actual sentences at apply time ("apply the
  change in 1 to 3 sentences"). So what the person approves today is a description, and the
  committed words are docs'.
- **Approval.** One ask from the reserved sender `retro`, a question `p<n>` per row. A row is
  approved only by `RetroApproved` → `TypedApproval` (`bus/typedapproval.go`): the ask's answer in
  `{p}:asks` and a `typed=yes` reply in `{p}:cmd`.
- **Routing and apply.** Master runs `retro route`. It records the outcomes, writes the rejected
  rows to `{p}:retros:rejected` (master-only kind, `bus/acl.go` `aclMasterOnly`) and sends
  `retro-apply-<task>` to docs. docs commits each accepted row on `retro/<task>` with trailers
  `Retro: <task> #<n>` and `Approved-By: <entry id>`, writes `docs/memory/retros/<date>-<task>.md`,
  and delivers. Master merges on the person's merge yes, as for any PR.
- **The rejected list** refuses a row whose file and normalised lesson repeat a rejection,
  whatever its evidence.
- **Nothing** knows "project" or "general". In this repository a retro may target
  `skills/*/SKILL.md` or `roles/*.md`, which ship to every project. So a project-specific rule
  already reaches other projects here, unreviewed for that.

### 2.1 What proves what today (the honest part)

| Claim | Proven at the broker? |
|---|---|
| The person typed yes to a retro row (`TypedApproval`) | **No.** `{p}:asks` and `{p}:cmd` are writable by the `agent` user. An agent can answer in the person's name (reproduced against the same check on quiet-update-drain-build, `e2f60774`). Only merge, drain and install yeses have a person-only proof key (`aclPersonOnly`). |
| foureyes approved (a verdict `reviewer: foureyes`) | **No.** `{p}:verdicts` is writable by every agent. |
| reviewer-codex approved | **No**, not from the ledger alone. The relay stops reviewer-codex from writing as anyone else. It does not stop another agent from writing a ledger line `reviewer: reviewer-codex`. What only the dispatcher writes is the relay's result hash, `{p}:outbox:reviewer-codex:result` (`aclDispatcherOnly`), pruned after a day. |
| Anything at all | **No, while `broker.acl` is `off`**, which is the live setting on this host today (`agentbus config`). With the ACL off every client writes every key. |

Two limits hold even with the ACL on, as for the merge yes:

- **An unsandboxed local process** running as the person's Unix user can read any password file
  (`redis-master.env`, `redis-busmon.env`, a reviewer's under `reviewer-auth/`) and connect as
  that user. The ACL then stops an honest agent that uses our CLI, and a sandboxed reviewer. It
  does not stop a hostile process on the host. This is the state the person already accepted for
  merge-ready.
- **A reviewer is an LLM reading text the proposer wrote.** Two approvals prove two reviews
  happened, not that the rule is good. The escalation list (§5) is what keeps the dangerous
  classes away from reviewers alone.

## 3. The shape

```
proposer ── retro propose ──▶ {p}:retros <task>       rows now carry the exact patch + digest
                               │
dispatcher (fenced) ── retro chore ──▶ classifies each row from its patch (§5)
   │                                  ├─ escalate ─▶ the person's ask, as today (proof key, §6.4)
   │                                  └─ peers ───▶ challenge peer A, peer B (subject retro-<task>)
peers ── verdict --digest ──▶ via the relay (§4.2)
dispatcher (fenced) ── judges ──▶ {p}:retros:peer <task>#<n>   approved | rejected | escalated
                                   └─ approved ─▶ retro-apply-<task> to docs
docs ── agentbus retro apply <task> ──▶ git apply of the exact patches, one commit each
master ── agentbus merge retro <pr> <head> ──▶ mechanical check, merge, Activity note (§6.3)
```

The three changes that carry the trust:

1. **The proposer writes the exact text** as a patch, so what reviewers approve is what lands.
2. **The dispatcher, not an agent, judges and classifies.** It reads only bus keys and the
   patch bytes the reviewers approved, never the repository, and writes its decision in a
   dispatcher-only key.
3. **The merge of a retro PR is checked by code** against the approved patches, so no agent's
   reading of a diff is trusted at merge.

## 4. Peer approval

### 4.1 The row carries its exact patch

- A row gains `patch`: a unified diff of `file` against `blob`, one hunk or a few, no
  file-mode lines, no renames. For a `new skill` row, a diff from `/dev/null`.
- It gains `digest` = `sha256(file "\n" blob "\n" patch)`, hex, computed by `retro propose`.
- `retro propose` checks, before storing: the patch applies to `blob` (`git apply --check` on the
  base's blob); `blob` is `file`'s blob on `origin/<base>` (as today); the patch touches only
  `file`. `change` stays, as the one-line description shown in lists.
- **The record keeps the patch, not docs' prose.** Reviewers read the patch against the file at
  `blob`. The applier applies the patch, never rewrites it.

### 4.2 Who reviews, and how a verdict binds to a row

- **`retro.peers`**, a new setting in `config/keys.go`: two role names, machine-only and
  `PersonOnly` (like `broker.reviewers`). Default `foureyes, reviewer-codex`. `agentbus config`
  warns, and the chore falls back to owner (§8), when the two are the same role, master, or two
  roles whose profiles name the same provider in `roles.toml`. The family is read from the
  manifest at the chore's start, never from a field a verdict carries.
- **The proposer is never a peer.** A retro whose owner is one of the two peers goes to the
  person (Q3 offers a third reviewer instead).
- **One challenge per peer per retro,** subject `retro-<task>`, opened by the dispatcher
  (a `request`-like entry from `retro`, fenced), each naming every peer-routed row with its
  digest. The peer reads the rows (`agentbus retro show <task>` prints file, blob, patch,
  evidence) and answers one verdict per row.
- **The verdict binds to the row's text:** an additive verdict field `digest`, written by
  `agentbus verdict --digest <hex>` (as `--head` was added for deliver), plus `ref` = the
  challenge id and a row number in the subject: `retro-<task>-p<n>`. A verdict whose digest is not
  the row's current digest counts for nothing, so a row changed after review needs new verdicts.
- **What the reviewer checks** (its skill's retro section, §10 PR 4), each one named in its
  verdict text:
  - each evidence id exists and supports the root cause;
  - the patch is minimal, does not contradict the file, does not duplicate a rule already there;
  - the row is not one of §5's classes (a reviewer may escalate, never de-escalate);
  - for a promotion (§7), no project text is left.
- **An escalation by a peer** is a verdict `reject` whose first word is `escalate:`. The chore
  reads it as "to the person", not as a rejection.

### 4.3 What proves the two approvals

A row is **peer-approved** only when the chore finds, for each of the two peers:

1. a verdict in `{p}:verdicts` with `decision approve`, `reviewer` = the peer, subject
   `retro-<task>-p<n>`, `ref` = the chore's challenge to that peer, `digest` = the row's;
2. **proof that the peer wrote it:**
   - **a relayed peer** (one in `broker.reviewers`, ACL on): the relay's result hash names that
     ledger entry as applied for that outbox. The relay's write is the dispatcher's; an agent
     cannot write the result hash under the ACL;
   - **a peer not relayed:** no proof exists today. §8 decides what that means: under
     `retro.approval = peers` the chore requires both peers to be relayed (Q1, recommended), so
     foureyes joins `broker.reviewers`.
3. the chore records the decision, with both ledger ids and both result-hash entries, in
   `{p}:retros:peer` field `<task>#<n>`, **a new dispatcher-only kind**. The result hash is pruned
   after a day; this record is the durable proof. It is written once (`HSETNX`), fenced by the
   dispatcher's lease.

Every later step (apply, merge check, digest, revert) reads `{p}:retros:peer` through one
function, `bus.RetroPeerApproved(task, n)`, as `RetroApproved` is today the one check of a typed
yes. No step reads verdicts for this any other way.

### 4.4 Outcomes

| Peer A | Peer B | Outcome |
|---|---|---|
| approve | approve | **approved**: applied (§6) |
| reject | reject | **rejected**: on the rejected list with both reasons (§4.5) |
| approve | reject (or the reverse) | **split**: to the person, as an ask (Q2: or rejected) |
| `escalate:` from either | any | **escalated**: to the person |
| no verdict in `retro.peer_timeout` (default 24 h) | | **escalated**: to the person, the late peer named |

The person's directive says both "any reject → rejected" and "split vote → the person"; Q2 asks
which one a split is. The table follows the reading that keeps both: a reject from both rejects,
one reject alone goes to the person.

### 4.5 Rejected, and "new evidence"

- A peer rejection goes on `{p}:retros:rejected` as today, value `<task>#<n>` plus the two
  verdict ids. The dispatcher writes it, so the kind's ACL gains the dispatcher as a writer
  (as `mergequeue:dropped` does for the dispatcher on a master-only kind).
- **New evidence lifts the block:** `retro propose` accepts a row that repeats a rejected file
  and lesson when one of its evidence ids is newer than the rejection (a stream id's time is
  after the rejection's record time). It still refuses a repeat with only old evidence. A
  person's `no` keeps today's rule: refused whatever the evidence, until the person clears it.

## 5. Always the person: classes decided without the proposer's tag

The proposer tags each row `scope` (`project` | `general`, §7) and may tag `escalate`. **A tag
can only add an escalation, never remove one.** The class is the OR of three sources:

1. **The proposer's tag** `escalate`.
2. **A computed check** over the row's `file` and `patch`, a pure Go function
   (`bus.RetroClass`) the chore runs on the stored bytes. No LLM, no repository read:
   - **removes or weakens:** the patch deletes or changes any non-blank line. Only pure additions
     go to peers. A reworded rule is a removal plus an addition, so it goes to the person. Over-
     matching is intended: a false alarm costs the person one answer.
   - **protected files:** `AGENTS.md`, `CLAUDE.md`, `roles/master.md`,
     `skills/agent-bus-master/SKILL.md`, `skills/agent-bus-security/SKILL.md`, any file under
     `docs/memory/decisions/`, and every file a promotion targets until Q5 says otherwise. The
     list is a constant in `bus`, edited only by a PR (which is itself merge policy).
   - **protected words** in the added lines, case-folded, as whole words or stems: security,
     secret, password, credential, token, key file, ACL, permission, allow, deny, sandbox, merge,
     deliver, push, approve/approval, verdict, review, typed, gate, retro, 4-eyes/foureyes,
     escalate, `--no-verify`, `--force`. A constant list; a hit names the word in the outcome.
   - **size:** more than 3 sentences or 600 characters added.
3. **Either peer's `escalate:`** (§4.2).

The person sees why: the ask's context says "escalated: <the rule that matched>". The checks run
twice: at `retro propose`, to tell the proposer early, and in the chore, which alone decides.

## 6. Who applies, and how it lands on dev

### 6.1 The applier

- **docs, as today,** woken by `retro-apply-<task>` from the chore. It runs
  `agentbus retro apply <task>`, a mechanical command:
  - branch `retro/<task>` from `origin/<base>`;
  - for each row whose `RetroPeerApproved` (or, for an escalated row, the person's proof, §6.4)
    passes: check `file`'s blob on the base equals `blob`, `git apply` the stored patch, commit
    alone with trailers `Retro: <task> #<n>`, `Retro-Digest: <digest>`, `Approved-By: <ledger
    id A>, <ledger id B>` (or the person's proof key);
  - a blob that moved: the row is a **conflict**, not applied, reported to master; a later retro
    proposes it again against the new blob (its digest changes, so it is reviewed again);
  - writes the record `docs/memory/retros/<date>-<task>.md` from the stored record.
- docs never edits the patch. The dispatcher never runs git (CLAUDE.md: never repository code).

### 6.2 Delivery

docs delivers as today (`agentbus deliver`, the PR to `dev`). The PR needs no new 4-eyes review
of the same text: the two peer verdicts were the review, bound to the digest. Its deliver proof
names them (Q4 asks whether to keep one ordinary review on top).

### 6.3 The merge without the person's `m`

Today every merge to dev waits on the person's merge yes (`MergeYesKey`, merge-ready). "No
prompt" therefore needs an exception, and an exception to merge policy is itself one of the
person's classes. So this is the person's choice (Q4). The recommended option:

- **`agentbus merge retro <pr> <head>`**, master's, replaces `merge approved` for a PR that is
  only a retro's apply. It passes only when, computed by code:
  - every commit on the PR carries `Retro: <task> #<n>` and `Retro-Digest:` of a row with a
    `{p}:retros:peer` record `approved` (or a person's proof for an escalated row);
  - the PR's diff against its merge-base equals exactly those patches plus the record file
    (`docs/memory/retros/<date>-<task>.md`), nothing else;
  - the merge queue says mergeable and CI is green, as for `merge approved`.
- Anything else is refused with the reason; the PR then waits for the person's `m` as any PR.
- On merge, an Activity entry (notify, not waking): "retro <task> #<n> applied: <lesson>
  (PR #<pr>, revert: `agentbus retro revert <task>#<n>`)".

### 6.4 The person's answer becomes a proof

Escalated rows keep today's ask. Today's `TypedApproval` is forgeable (§2.1), so this build gives
retro answers the merge yes's treatment: busmon writes `{p}:retroyes:<task>-p<n>-<nonce>`, an
`aclPersonOnly` kind, when the person answers `yes`, and `RetroApproved` requires it whenever
`MergeACLEnforced` says the ACL is on. With the ACL off it falls back to today's check and says
so. This closes the gap for `retro.approval = owner` too.

## 7. Project and general: lessons that outlive the project

### 7.1 The tag, checked

- Each row carries `scope`. **`general` is a claim the code checks; `project` is never
  challenged.** A row tagged `general` is read as `project` when its added text contains any of:
  - the project's name, its repository's paths (any token that is an existing path on the base),
    its agent names other than the standard roles, a bus id, a URL, an e-mail, a host name;
  - an identifier defined in the repository's code: a token in camelCase, PascalCase,
    snake_case or `a.b` form that `git grep -w` finds on the base;
  - a person's name from the identity registry; anything `health.Sensitive` or `internal/scrub`
    flags.
- `retro propose` runs this check and stores its result. The proposer's process runs it, so a
  peer re-checks it (§4.2's list). The chore does not repeat the git part: it cannot read the
  repository.

### 7.2 In this repository, the scope picks the file

agent-bus-monitor is both a project and the template source. A `project` row here must not
target `skills/` or `roles/`, which ship to every project: its destination is a context file
(`AGENTS.md` (an escalation), `CLAUDE.md`, a `docs/memory/lessons/` note). `retro propose` refuses
the mix. A `general` row here may target `skills/` and `roles/`, and that is the promotion.

### 7.3 Promotion from another project

- After a `general` row is merged in project X, **docs files the promotion**:
  `agentbus retro promote <task>#<n> --file <patch>`. The patch is a new text, rewritten
  project-neutral, against a file of agent-bus's `skills/` or `roles/` at its blob on
  agent-bus-monitor's base.
- The promotion is a retro row of **agent-bus-monitor** (the template project), filed in its
  `{abm}:retros` (Q5 offers a queue instead), with `evidence` = the X row's peer record and merge
  commit, `scope = general`, `origin = X/<task>#<n>`.
- **Stripping, checked by code, before it is filed:** the §7.1 check runs with X's name, X's
  repository paths, X's identifiers (`git grep -w` in X's checkout), X's agents. Any hit refuses
  the promotion, naming the field and the kind of hit, never the value. Then the strip check of
  agent-bus-monitor itself runs as for any `general` row there.
- **It is approved by agent-bus-monitor's peers,** never X's, under the same rules (§4, §5).
  Promotion targets are protected files until Q5 says otherwise, so by default every promotion
  goes to the person.
- **Reaching a fresh project:** a merged template change reaches `agentbus init` projects only
  through a release and `agentbus update`, because a project reads its role files and skills from
  the installed agent-bus (`rolecfg/launch.go` `promptFor`, `skillRoots`). The person's
  acceptance test is therefore: merged, released, updated, then `agentbus init` in a scratch
  directory and the rule present in the launched role's prompt.

## 8. `retro.approval = owner | peers`

- New setting, project-level and `PersonOnly`, default `peers` (the person's word).
- **`peers` needs the proof to exist.** The chore routes rows to peers only when `broker.acl` is
  `on` and both `retro.peers` are in `broker.reviewers` (Q1). Otherwise every row goes to the
  person as under `owner`, and `agentbus config` and the health page say why ("retro.approval
  peers inactive: broker.acl off"). Unknown is never peers.
- `owner` is today's flow, with §6.4's proof.
- The switch takes effect at the chore's next pass. A retro filed under one mode is judged under
  the mode in force when its row is classified, recorded on the row.

## 9. The safety net

- **Activity notes,** one per applied row (§6.3), one per peer rejection, one per escalation,
  each from `retro`, not waking.
- **The weekly digest:** the dispatcher's retro chore writes one report a week, Monday 08:00 in
  the host's time zone, to the person's Activity: rules applied (with PR and revert command),
  rejected (with the reasons), escalated and still waiting, conflicts. Read from
  `{p}:retros:peer` and the records, never from memory. Empty weeks write one line.
- **`agentbus retro revert <task>#<n>`:**
  - the person's command (`agentcaller.Refuse`, and under the ACL a `{p}:retroyes:revert-…` proof
    written as busmon);
  - sends `retro-revert-<task>-<n>` to docs: `git revert` of the commit carrying that trailer, on
    `retro-revert/<task>-<n>` from `origin/<base>`, trailer `Retro-Revert: <task> #<n>`;
  - the row goes on the rejected list (`reverted by the person`), so it is not proposed again
    without new evidence;
  - merged by `agentbus merge retro`, which accepts a PR that is exactly the inverse of an applied
    row's commit and carries a revert proof; a revert that conflicts (the file changed since) is
    reported to master and waits for the person.
  - for a promoted rule, the revert in X does not revert the template; the digest names both so
    the person can revert each.

## 10. Build: small PRs, each from origin/dev

1. **The proof gap first (security).** `{p}:retroyes:*` person-only kind, busmon's write on a
   retro yes, `RetroApproved` requiring it under the ACL (§6.4). Useful alone, `owner` mode.
2. **Exact patches.** `patch` and `digest` on the row, `retro propose`'s checks, `retro show`
   prints them, `agentbus retro apply` (mechanical apply and commits), docs' skill updated.
   Still the person's approval for every row.
3. **The class and the scope.** `bus.RetroClass` (§5), the `scope` tag and §7.1's check, §7.2's
   destination rule, the propose-time report. No routing yet.
4. **Peer review.** `retro.peers`, `retro.approval`, `retro.peer_timeout` in `config/keys.go`;
   the verdict's `digest` field and `--digest`; the dispatcher's retro chore (challenges,
   judge, `{p}:retros:peer` dispatcher-only kind, timeout, rejected-list writer, Activity
   notes); `RetroPeerApproved`; the peers' skill section. Requires foureyes in
   `broker.reviewers` per Q1, a person's setting.
5. **The merge.** `agentbus merge retro` (§6.3), master's skill. Only if Q4 = A.
6. **The safety net.** Weekly digest, `retro revert`, revert merge.
7. **Promotion.** `agentbus retro promote`, X-side strip check, filing in agent-bus-monitor,
   the docs skill's promotion step.

Each PR runs the release gate (`AGENTBUS_RELEASE_GATE=1`) and the update-from-previous check;
none edits `roles.toml`.

## 11. Tests, on the disposable broker only

- **Forgery (the ACL on, `aclClientAs(t, b.r, ACLAgent)`):** an agent writes a ledger line
  `reviewer: reviewer-codex, approve, digest ok`: `RetroPeerApproved` refuses. An agent answers a
  retro ask in the person's name: `RetroApproved` refuses. An agent writes `{p}:retros:peer`:
  NOPERM.
- **Digest binding:** two approvals on digest D, the row's patch then changed (new digest):
  not approved. An approval with the right digest under another row's subject: not counted.
- **Same reviewer twice, same family, proposer as peer:** each refused or escalated (§4.2).
- **Outcomes table** (§4.4), each row, including the timeout with a fake clock.
- **`RetroClass`:** a pure addition passes; one changed line, a protected file, each protected
  word, 4 sentences: each escalates and names its reason. A mutant dropping the deletion check
  must fail a test.
- **Scope:** a `general` row naming `takeSnapshot` (or any identifier `git grep` finds), a repo
  path, the project's name, a bus id, a URL: read as `project`. In this repository, a `project`
  row aimed at `skills/`: refused.
- **`merge retro`:** passes a PR of exactly the approved patches plus the record; refuses an
  extra hunk, an extra file, a commit without trailers, a digest without a peer record, a row
  escalated without the person's proof.
- **`retro.approval = peers` with the ACL off:** every row goes to the person, and config says
  why.
- **Promotion strip:** a patch carrying X's name or an identifier of X's code is refused before
  filing; the refusal never prints the value.
- **The acceptance tests** of §1 as one test each, the third one ending at the merged template
  file (the release and `agentbus init` step is the person's live check).

## 12. Questions for the person (through master, one ask, recommended first)

Ready to put in French as they stand: short, one decision each.

- **Q1. Who counts as a proven peer?**
  - **A (recommended):** peer mode works only with the broker ACL on and both peers routed
    through the relay. foureyes joins `broker.reviewers` with reviewer-codex. Until then, every
    retro goes to you as today.
  - B: peer mode works now, the ACL off. Any agent could then forge both approvals; you accept it
    as for the rest of the bus today.
- **Q2. One peer approves, the other rejects:**
  - **A (recommended):** it comes to you.
  - B: it is rejected (your "any reject").
- **Q3. The proposer is one of the two peers (foureyes ran the retro):**
  - **A (recommended):** it comes to you.
  - B: a third reviewer of another family replaces it (security).
- **Q4. How a peer-approved rule reaches dev:**
  - **A (recommended):** master merges it with no `m` from you, only when a code check finds the
    PR is exactly the approved patches. You see it in Activity and can revert it.
  - B: you still press `m` on each retro PR (one press per retro, not one answer per rule).
  - C: as A, plus one ordinary review of the PR by foureyes.
- **Q5. Promotion to agent-bus's templates:**
  - **A (recommended):** every promotion comes to you, at least for the first months: it changes
    what every future project starts with.
  - B: promotions follow peer approval like any rule, unless §5's classes catch them.
- **Q6. Where a promotion is filed:**
  - **A (recommended):** as a retro of agent-bus-monitor, reviewed by its peers.
  - B: in a queue the agent-bus-monitor master pulls from once a week.

## 13. What this does not do

- No LLM judges the class, the scope or the merge: they are computed; LLMs review.
- No apply without either two proven peer approvals or the person's proven yes.
- No dispatcher git, push or repository code. No push outside delivery.
- No silent de-escalation: a tag, a peer or a config can add an escalation, never remove one.
- No proof against a hostile local process that reads the password files (§2.1).
