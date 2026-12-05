# Retro approval by two peers, and lessons that outlive the project (retro-peer-approval)

- Status: design note r3, for review under subject `retro-peer-approval-spec` (foureyes,
  reviewer-codex, security). Not built.
  - r3, foureyes r2's note on the lists' width is Q7.
  - r3, reviewer-codex r2 (verdict `1796465090266-0`): a peer writing `{p}:retros` with a
    non-peer owner. §4.2 now says what stops it (the reviewer user has no write there,
    `bus/aclreviewer.go:63-66`), what does not (a peer that reads another user's password file:
    foureyes runs unsandboxed), why a stamp on every proposal cannot be built, and what the residual
    costs; a test and Q1's text carry it.
  - r2, foureyes r1 (verdict `1796464337426-0`, checked against `81446938`):
    - one challenge per row and peer, subject `retropeer-<task>-p<n>`: the relay refuses a verdict
      whose subject is not its challenge's (`bus/relay.go:280`), and the first verdict closes the
      gate (§4.2);
    - the proof is the reviewer's outbox entry and the relay's `applied` answer to it, not a ledger
      line: the result hash names no ledger id (`bus/relay.go:318`) (§4.3);
    - a pure addition can weaken a rule: weakening words join the computed check, and the class is
      said to rest on the peers too (§5, §13); the review rules' own files are protected;
    - the record and the journal line are rendered from the stored record and compared byte for
      byte at merge (§6.1, §6.3);
    - minor: new evidence (§4.5), `CLAUDE.md` in §7.2, the challenger `retro` (§4.2), the ACL in
      Q1.
  - r2, security r1 (verdict `1796464343047-0`):
    - F1: `{p}:retros` is agent-writable, so the approved bytes are copied into the
      dispatcher-only record, the chore recomputes the digest and re-runs every computable check
      on those bytes, and apply, merge and the person's proof all hash what they use (§4.1, §4.3,
      §6, §6.4);
    - F2: the outbox pair, as for foureyes' point 2; the proof is recorded when seen (§4.3);
    - F3: one patch parser, Unicode normalisation and hidden characters, clean case-insensitive
      paths, more exception stems (§5);
    - N1: the head's tree compared whole, no merge commits, only that head merged (§6.3); N2: who
      the proposer is (§4.2); N3: as foureyes' new-evidence point (§4.5).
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
   │                                  └─ peers ───▶ challenge peer A, peer B per row (retropeer-<task>-p<n>)
peers ── verdict --digest ──▶ their outbox ──▶ the relay (§4.2, §4.3)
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
- **`{p}:retros` is agent-writable** (only `retros:rejected` is master-only, `bus/acl.go:42`).
  Every check above runs in the proposer's own process, and any agent can rewrite a row after it
  was checked, classified or approved. So nothing downstream trusts the row:
  - **the chore never reads the `digest` field.** When it classifies a row it recomputes
    `sha256(file "\n" blob "\n" patch)` from the bytes, re-runs every check it can compute on
    those bytes (the one parser of §5, the destination allowlist, §7.2's rule, the size cap,
    `RetroClass`), and **copies the patch bytes, the digest and the class into
    `{p}:retros:peer`** (dispatcher-only, §4.3) before it opens any challenge;
  - the challenges name that digest; a peer's verdict must carry it;
  - from then on **apply, merge and revert read the patch from `{p}:retros:peer`**, never from
    `{p}:retros`, and hash what they use against the recorded digest. A row rewritten after the
    chore read it changes nothing that lands; a row rewritten before is what the peers saw.

### 4.2 Who reviews, and how a verdict binds to a row

- **`retro.peers`**, a new setting in `config/keys.go`: two role names, machine-only and
  `PersonOnly` (like `broker.reviewers`). Default `foureyes, reviewer-codex`. `agentbus config`
  warns, and the chore falls back to owner (§8), when the two are the same role, master, or two
  roles whose profiles name the same provider in `roles.toml`. The family is read from the
  manifest at the chore's start, never from a field a verdict carries.
- **The proposer is never a peer.** A retro whose owner is one of the two peers goes to the
  person (Q3 offers a third reviewer instead).
- **Who the proposer is.** The `owner` field is agent-writable, so it proves nothing by itself.
  What holds is the other side: under Q1-A both peers are relayed, and a relayed reviewer writes
  only its outbox. The relay accepts no retro verb today, so **a peer cannot file a retro**, and a
  record naming a peer as its owner did not come from that peer. PR 4 adds a relay verb
  `retro-propose` for the relayed reviewers, with the owner stamped by the relay and recorded by
  the chore beside the row; the chore takes the proposer from that stamp when there is one. A
  record whose `owner` is a relayed reviewer without that stamp is refused, logged, never
  reviewed. Any other owner is taken as an agent that is not a peer.
- **Why a peer cannot forge a non-peer owner, and where that stops** (reviewer-codex r2):
  - **What stops it.** A relayed reviewer's broker user `rev:<p>:<role>` may `XADD` only its own
    outbox, and touch only its inbox, receiver and armed keys (`ReviewerACLRules`,
    `bus/aclreviewer.go:63-66`). It has no `HSET` anywhere, so through our CLI, whatever
    identity it claims, it cannot write `{p}:retros`: the CLI picks the reviewer's user from its
    process ancestry, not from its claimed name (reviewer-acl-user §4). Tested (§11).
  - **Where it stops.** A peer process that reads another user's password file
    (`redis-agent.env`) connects as `agent` and can write a retro with any owner. reviewer-codex
    cannot: its sandbox reads only its own password file (reviewer-acl-user §5, the password
    wall). **foureyes runs without a sandbox**, so it can. This is §2.1's local-process limit, the
    one the merge yes lives with too.
  - **Why not a stamp on every proposal.** Only a relayed reviewer has an identity the broker
    authenticates. coder, coder2, docs and master write as `agent` or `master`, which any of them
    can claim. A rule that every proposal carry an authenticated stamp would let only the
    reviewers propose, which ends retros for everyone else.
  - **What the residual costs.** A peer that breaks out this way gets its own row reviewed by
    itself and by **the other peer**, of another family, who still has to approve the exact
    bytes. One approval is no longer independent; the second still is, and §5's classes still go
    to the person whatever the peers say.
  - **Closing it** needs foureyes behind the same wall as reviewer-codex (a sandbox that cannot
    read the other password files, or its own OS user). That is Q1's option A+ below, the
    person's choice; until then the spec says plainly that one of the two approvals can be the
    author's own when that author is foureyes acting outside our CLI.
- **One challenge per row and per peer,** subject `retropeer-<task>-p<n>`, opened by the
  dispatcher's chore (fenced) with the challenger `retro`. One per row because the relay relays a
  verdict only for its challenge's own subject (`bus/relay.go:280`), and the first verdict closes
  the gate. The prefix `retropeer-` keeps it apart from `retro-<task>` and `pr-retro-<task>`, the
  subjects docs' apply PRs are already reviewed under. The challenge text names the row's digest.
  The peer reads the row (`agentbus retro show <task>` prints file, blob, patch, evidence).
- **The verdict's author is `retro`,** the challenger: `ChallengeAuthorOK` (`bus/gates.go:250`)
  accepts a verdict only from the agent that opened the gate (or the conductor, or master).
- **The verdict binds to the row's text:** an additive verdict field `digest`, written by
  `agentbus verdict --digest <hex>` (as `--head` was added for deliver), with `ref` = the
  challenge id and subject `retropeer-<task>-p<n>`. The relay's `planVerdict` and
  `verdictValues` build a verdict from a fixed list of arguments today, so PR 4 adds `digest` to
  both, or the relay drops it. A verdict whose digest is not the row's current digest counts for
  nothing, so a row changed after review needs new verdicts.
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

1. **the peer's outbox entry,** in `{p}:outbox:<peer>` (`aclReviewerOnly`: under the ACL only
   that reviewer's user writes it), whose verb is `verdict` and whose arguments are `decision
   approve`, subject `retropeer-<task>-p<n>`, `ref` = the chore's challenge to that peer, and
   `digest` = the row's;
2. **the relay's answer to that entry,** `applied`, in `{p}:outbox:<peer>:result` keyed by the
   outbox entry's id (`aclDispatcherOnly`: only the relay writes it).

The pair is the proof. The ledger line the relay wrote proves nothing by itself: any agent can
write `{p}:verdicts`, and the result hash names no ledger id (its text is "verdict recorded:
…", `bus/relay.go:318`).

- **A peer not relayed** has no such pair, so there is no proof. Under `retro.approval = peers`
  the chore requires both peers in `broker.reviewers` (Q1, recommended), so foureyes joins it.
- **The proof is recorded when it is seen.** `FencedPruneOutbox` drops answered entries and
  their results together after a day, and `retro.peer_timeout` is a day too. So the chore does not
  wait for both peers to read them: on each relay answer to a `retropeer-` verdict (and on a pass
  every few minutes) it copies that peer's pair (outbox id, its arguments, the result's state and
  `at`) into `{p}:retros:peer` at once. A row whose pair is gone, or was never found, before both
  are recorded **escalates** to the person. Never approved on a missing proof.
- **The record:** `{p}:retros:peer` field `<task>#<n>`, **a new dispatcher-only kind**, holds
  the row's patch bytes, digest, class and mode (§8) from classification; each peer's pair as
  it is seen; then the decision. Each part is written once, fenced by the dispatcher's lease.
  This is the durable proof once the pairs are pruned.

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
  and lesson when one of its evidence ids is newer than the rejection and was not written by the
  proposer (its `from`). It still refuses a repeat with only old evidence. `from` is forgeable by
  any agent (§2.1), so this check only filters honest mistakes: **the peers judge** whether the
  new evidence is new and independent, and the challenge text names the earlier rejection and
  its reasons. A
  person's `no` keeps today's rule: refused whatever the evidence, until the person clears it.

## 5. Always the person: classes decided without the proposer's tag

The proposer tags each row `scope` (`project` | `general`, §7) and may tag `escalate`. **A tag
can only add an escalation, never remove one.** The class is the OR of three sources:

1. **The proposer's tag** `escalate`.
2. **A computed check** over the row's `file` and `patch`, a pure Go function
   (`bus.RetroClass`) the chore runs on the bytes it copied (§4.1). No LLM, no repository read.
   - **One parser** (`bus.ParseRetroPatch`), used by `RetroClass`, `retro propose`, `retro apply`
     and `merge retro` alike. It refuses: a second file section; `diff --git`, `---` or `+++`
     paths other than `file`; rename, copy, mode, index-mode or binary lines; a
     `\ No newline at end of file` marker or a CR at a line's end that changes an existing line.
   - **Text is normalised** before any word check: NFKC, then case folding. An added line that
     holds a format character (Unicode Cf), a bidi control, a zero-width character, or a word
     that mixes scripts (a homoglyph) **escalates** by itself.
   - **Paths are clean and compared case-insensitively** (APFS): `file` must equal its
     `path.Clean` form, with no `..`, no leading `/`, no `./`.
   - **removes or weakens:** the patch deletes or changes any non-blank line. Only pure additions
     go to peers. A reworded rule is a removal plus an addition, so it goes to the person. Over-
     matching is intended: a false alarm costs the person one answer.
   - **weakening by addition:** an added line holding an exception, a negation or a dispensation
     (unless, except, skip, ignore, override, bypass, no need, not needed, not required, optional,
     instead, no longer, only when, may omit, does not apply), or naming a check (test, suite,
     check, mutant, review, CI). "A docs-only change needs no
     test run" deletes nothing and holds no protected word; this catches it.
   - **protected files:** `AGENTS.md`, `CLAUDE.md`, `roles/master.md`, the role file of each
     `retro.peers` role, `roles/security.md`, `roles/docs.md` (the applier),
     `skills/agent-bus/SKILL.md`, `skills/agent-bus-master/SKILL.md`,
     `skills/agent-bus-security/SKILL.md`, `skills/agent-bus-docs/SKILL.md`,
     `skills/code-review/` (the review rules live in these), any file under
     `docs/memory/decisions/`, and every file a promotion targets until Q5 says otherwise. The
     fixed part is a constant in `bus`, edited only by a PR (which is itself merge policy).
   - **protected words** in the added lines, case-folded, as whole words or stems: security,
     secret, password, credential, token, key file, ACL, permission, allow, deny, sandbox, merge,
     deliver, push, approve/approval, verdict, review, typed, gate, retro, 4-eyes/foureyes,
     escalate, `--no-verify`, `--force`. A constant list; a hit names the word in the outcome.
   - **size:** more than 3 sentences or 600 characters added.
3. **Either peer's `escalate:`** (§4.2).

**What the computed check cannot do.** Words and line counts catch the common shapes, not every
weakening: a rule can be weakened in words no list holds. The class therefore rests on two
things, the computed check and the peers' review, and the peers' checklist names this class
first. The computed part is a floor that no tag lowers, not a proof that a rule is harmless.

The person sees why: the ask's context says "escalated: <the rule that matched>". The checks run
twice: at `retro propose`, to tell the proposer early, and in the chore, which alone decides.

## 6. Who applies, and how it lands on dev

### 6.1 The applier

- **docs, as today,** woken by `retro-apply-<task>` from the chore. It runs
  `agentbus retro apply <task>`, a mechanical command:
  - branch `retro/<task>` from `origin/<base>`;
  - for each row whose `RetroPeerApproved` (or, for an escalated row, the person's proof, §6.4)
    passes: read the patch from `{p}:retros:peer`, hash it against the recorded digest, check
    `file`'s blob on the base equals `blob`, `git apply` it, commit
    alone with trailers `Retro: <task> #<n>`, `Retro-Digest: <digest>`, `Approved-By: <outbox
    id A>, <outbox id B>` (or the person's proof key);
  - a blob that moved: the row is a **conflict**, not applied, reported to master; a later retro
    proposes it again against the new blob (its digest changes, so it is reviewed again);
  - **renders** the record `docs/memory/retros/<date>-<task>.md` and its line in
    `docs/memory/journal/INDEX.md` from the stored record and `{p}:retros:peer`, by one function
    (`bus.RenderRetroRecord`). docs writes neither by hand: both land in shared memory that
    agents read, so their bytes must be as checked as the rules.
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
  - **the head's tree equals** the base's tree with exactly the patches recorded in
    `{p}:retros:peer` applied (each hashed against its recorded digest first), plus the record
    file and the journal line, which `merge retro` renders again from the dispatcher's record and
    compares **byte for byte**; nothing else. The `Retro-Digest` trailer is read only to pair a
    commit with its row, never trusted;
  - the PR holds no merge commit, and master merges **only that head**: a new push voids it;
  - the merge queue says mergeable and CI is green, as for `merge approved`.
- Anything else is refused with the reason; the PR then waits for the person's `m` as any PR.
- On merge, an Activity entry (notify, not waking): "retro <task> #<n> applied: <lesson>
  (PR #<pr>, revert: `agentbus retro revert <task>#<n>`)".

### 6.4 The person's answer becomes a proof

Escalated rows keep today's ask. Today's `TypedApproval` is forgeable (§2.1), so this build gives
retro answers the merge yes's treatment: busmon writes `{p}:retroyes:<task>-p<n>-<nonce>`, an
`aclPersonOnly` kind, when the person answers `yes`. Its value carries **the digest the person
was shown** (the ask shows the patch from `{p}:retros:peer`, never from `{p}:retros`), and
`RetroApproved` compares it with the recorded digest. `RetroApproved` requires the key whenever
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
(`AGENTS.md` or `CLAUDE.md`, both escalations under §5, or a `docs/memory/lessons/` note). `retro propose` refuses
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
2. **Exact patches.** `patch` and `digest` on the row, `bus.ParseRetroPatch` (§5's one parser),
   `retro propose`'s checks, `retro show` prints them, `agentbus retro apply` (mechanical apply and commits), docs' skill updated.
   Still the person's approval for every row.
3. **The class and the scope.** `bus.RetroClass` (§5), the `scope` tag and §7.1's check, §7.2's
   destination rule, the propose-time report. No routing yet.
4. **Peer review.** `retro.peers`, `retro.approval`, `retro.peer_timeout` in `config/keys.go`;
   the verdict's `digest` field and `--digest`, carried by the relay's `planVerdict` and
   `verdictValues`; the relay verb `retro-propose` with the owner stamped (§4.2); the
   dispatcher's retro chore (bytes copied and re-checked, per-row challenges, pairs recorded when
   seen, judge, `{p}:retros:peer` dispatcher-only kind, timeout, rejected-list writer, Activity
   notes); `retro apply` switched to the recorded bytes; `RetroPeerApproved`; the peers' skill section. Requires foureyes in
   `broker.reviewers` per Q1, a person's setting.
5. **The merge.** `agentbus merge retro` (§6.3), master's skill. Only if Q4 = A.
6. **The safety net.** Weekly digest, `retro revert`, revert merge.
7. **Promotion.** `agentbus retro promote`, X-side strip check, filing in agent-bus-monitor,
   the docs skill's promotion step.

Each PR runs the release gate (`AGENTBUS_RELEASE_GATE=1`) and the update-from-previous check;
none edits `roles.toml`.

## 11. Tests, on the disposable broker only

- **Forgery (the ACL on, `aclClientAs(t, b.r, ACLAgent)`):** an agent writes a ledger line
  `reviewer: reviewer-codex, approve, digest ok`: no approval. An agent writes a peer's outbox or
  its result hash: NOPERM. An outbox entry with no `applied` result, or a pruned pair: the row
  escalates.
- **Bytes swapped after approval (security F1):** an agent rewrites the row's patch in
  `{p}:retros` after both approvals, once with the old digest field, once with a recomputed one:
  `retro apply` and `merge retro` both use the recorded bytes and land the approved text, or
  refuse a head that holds the new one. A forged ledger line identical to a relayed one but for
  its id: not counted. A `retroyes` key for another digest: refused.
- **Parser and normalisation:** a second file section, a rename, a mode line, a `\ No newline`
  trick, a CRLF change, a zero-width or bidi character, a Cyrillic homoglyph in "skip", `Roles/Master.md`
  and `./roles/master.md`: each refused or escalated.
- **Proposer stamp:** a record whose owner is a relayed peer, filed outside the relay: refused.
  A client as `rev:<p>:foureyes` and one as `rev:<p>:reviewer-codex` each try `HSET {p}:retros`:
  NOPERM.
- **Per-row gates:** two rows, each peer approves row 1 only: row 1 approved, row 2 waits, then
  escalates at the timeout. A verdict under `retro-<task>` (docs' subject) counts for nothing.
- **The relay carries `digest`:** a relayed verdict keeps its digest in the outbox args and the
  ledger (a mutant dropping it in `planVerdict` fails). An agent answers a
  retro ask in the person's name: `RetroApproved` refuses. An agent writes `{p}:retros:peer`:
  NOPERM.
- **Digest binding:** two approvals on digest D, the row's patch then changed (new digest):
  not approved. An approval with the right digest under another row's subject: not counted.
- **Same reviewer twice, same family, proposer as peer:** each refused or escalated (§4.2).
- **Outcomes table** (§4.4), each row, including the timeout with a fake clock.
- **`RetroClass`:** a neutral pure addition passes; one changed line, a protected file, each
  protected word, a weakening addition ("a docs-only change needs no test run"), 4 sentences:
  each escalates and names its reason. A mutant dropping the deletion check
  must fail a test.
- **Scope:** a `general` row naming `takeSnapshot` (or any identifier `git grep` finds), a repo
  path, the project's name, a bus id, a URL: read as `project`. In this repository, a `project`
  row aimed at `skills/`: refused.
- **`merge retro`:** passes a PR of exactly the approved patches plus the rendered record and
  journal line; refuses one changed byte in the record or the journal line, an extra hunk, an
  extra file, a commit without trailers, a digest without a peer record, a row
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
    through the relay. foureyes joins `broker.reviewers` with reviewer-codex. The ACL is off on
    this host today: until you turn it on (`./setup.sh acl on`), every retro goes to you as today,
    and your first acceptance test cannot pass live. One gap stays: foureyes has no sandbox, so if
    it ever goes around our tools it could file a rule under another agent's name and approve it
    itself; reviewer-codex's approval would still be needed.
  - A+: as A, and foureyes is also put in a sandbox (or its own system user) so that gap closes.
    More setup work, a later step.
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

- **Q7. How wide the word lists of §5 are** (foureyes r2): with "test", "check" and "review" on
  the lists, 4 of the 5 retros on dev would still have come to you, so you would be spared about 1
  answer in 5, not 9 in 10.
  - **A (recommended):** start wide, and after a month measure the lists against the retros
    actually filed, then narrow them in a PR you approve.
  - B: narrow them now to the dispensation forms only ("no test", "skip the check", "without
    review").

## 13. What this does not do

- No LLM decides the merge, and no LLM lowers a class or a scope: the computed checks set a
  floor. Above that floor the class rests on the peers' review too (§5): a weakening in words no
  list holds is theirs to catch.
- No apply without either two proven peer approvals or the person's proven yes.
- No dispatcher git, push or repository code. No push outside delivery.
- No silent de-escalation: a tag, a peer or a config can add an escalation, never remove one.
- No proof against a hostile local process that reads the password files (§2.1).
