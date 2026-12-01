# reviewer-codex's recurring approvals: the smallest durable rule (codex-auto-approve)

- Status: design note r6, spec only, for review (subject `codex-auto-approve`). Not built.
  - r6, reviewer-codex r5: `<p>:agents` is writable by every agent's broker user, so a coder
    could write its own pid into reviewer-codex's snapshot and pass r5's `IsSelf`. The proof
    now comes from the holder alone, which no agent can steer, and it reads no broker key
    (§4 A).
  - r5, reviewer-codex r4: `agentcaller.Ancestor` lists every project with `SCAN *`
    (`bus.Projects`), which the reviewer ACL user is denied (reviewer-acl §2). The binding now
    reads one field of the call's own project, so it holds under that user too (§4 A).
  - r4, reviewer-codex r2: the `verdict` rule stopped at the verb, so any other Codex role
    launched on this host would match it and record its own verdicts with no prompt. Now every
    allowed call names the role in its tokens: `verdict` gains `--as <role>`, first after the
    verb, and the one rule pins `<verb> <role>` for all three verbs. The caller binding (r3)
    covers `--as` too.
  - r3, reviewer-codex r1: the rules file is in the user layer, so any Codex session of the
    person matches it, and `report`/`status` publish the positional name as given
    (`cmd/agentbus/main.go` to `Bus.Status`, `reports.go` to `ReportActions`). A pattern cannot
    bind the name to the caller, so the CLI does: §4 A "The name bound to the caller".
  - r2, foureyes r1: `report` and `status` take their author as a positional argument, so r1's
    rule let the reviewer write as master or coder with no prompt (probed). The role is now
    pinned in the pattern, one rule per kind (§4 A); §1's counts corrected from foureyes' recount.
- Date: 2026-12-01. Author: architect. Base: origin/dev `6f47cc51`.
- Source: the person's question, relayed by master as task `codex-auto-approve`
  (cmd 1796145989450-0). Can reviewer-codex's recurring approval prompts (`go test` in its
  worktree, verdict, report and status writes) be auto-approved? Find the smallest durable rule in
  the codex profile, consistent with the reviewer ACL decision (`reviewer-acl-user`, r5, not
  merged) and `codex-sandbox-network` (r3, on dev). Add no new dependency.
- Related decided spec: `bounded-auto-approve` r2 (on dev, not built). Its §3.2 names this route:
  Codex's own `prefix_rule` files.

## 1. What asks today (measured on this host, 2026-12-01)

These figures come from the reviewer's Codex session of the day
(`~/.codex/sessions/2026/12/01/rollout-…-01a231bc-….jsonl`) and its auto-review thread
(`…-01a231dd-….jsonl`, `thread_source = guardian_review`).

| Escalations (`require_escalated`) | Count |
|---|---|
| bus calls: verdict 21-23, status 11-13, thread 3-7, board 2 | ~37-45 |
| `go test` through `agentbus run --cap`, every one with an `AGENTBUS_TEST_REDIS_URL=…` prefix | 6 |
| the disposable broker: `redis-server` start, `redis-cli` ping and shutdown, `cat` of its log | ~11 |
| git in a review worktree (`worktree add/remove`, `show`, `rev-parse`) | ~5 |
| **total** | **~60** |

- The profile is `sandbox = "read-only"`, `approval = "on-request"`, `reviewer = "auto_review"`
  (`roles.toml` `[profiles.codex-review.options]`).
- The read-only sandbox has no network (codex-sandbox-network §1). So every bus call and every
  test broker needs an escalation, and Codex's auto review (the "guardian") judges it.
- The guardian answered `allow` 21 times out of 21 that day. Each judgement costs a model turn
  and shows in the pane as a pending approval. That, presumably, is what the person sees.
- I could not tell from the logs which of the ~60 the person answered by hand. The guardian thread
  holds 21 verdicts, and the person's saved rules (§2) matched others.

## 2. Found on the way: the reviewer already runs with broad saved allows

- Codex loads `~/.codex/rules/*.rules` for every session. The launch sets no `CODEX_HOME`
  (`rolecfg` has no reference to it), so reviewer-codex loads the person's
  `~/.codex/rules/default.rules`. That file holds 231 rules, every one `allow`, saved from
  "don't ask again" answers in other projects since May.
- **An `allow` runs the command outside the sandbox.** This holds when every segment matches an
  allow rule (Codex `core/src/exec_policy.rs`, `Decision::Allow` with `bypass_sandbox`).
- These rules apply to reviewer-codex today, with no prompt and outside the sandbox:

| Line | Rule | Why it matters |
|---|---|---|
| 1 | `["agentbus"]` | every verb: `deliver`, `promote`, `merge-queue drop`, `request`, `plan`… |
| 52 | `["git", "push"]` | any push, `--force` included |
| 100, 121, 122 | `["git", "merge"]`, `["git", "add"]`, `["git", "commit"]` | writes in any checkout |
| 14 | `["redis-cli", "-p", "6380"]` | the production broker, any command (`FLUSHALL` included) |
| 19 | `["docker", "compose", "exec"]` | a shell in any compose container |
| 44 | `["ssh", "-o", "BatchMode=yes"]` | any host |

- `roles.toml`'s `[roles.reviewer-codex.tool_rules] deny = ["Bash(agentbus deliver *)"]` is a
  Claude Code rule. Nothing translates it for Codex (bounded-auto §2.3: "a client for which
  agentbus writes no per-command rules: Codex"), so it does not hold for this role.
- bounded-auto §3.3 (decided) would refuse this launch as soon as it is built, because lines 1, 52
  and 100 match the danger list.
- **agentbus never edits that file** (bounded-auto §3.3). Removing those lines is the person's
  act. It is the first recommendation (Q2) and it stands whatever option is chosen: no new
  allow is worth much while `["agentbus"]` and `["git", "push"]` stand beside it.

## 3. How a Codex rule matches (Codex 0.169, probed with `codex execpolicy check`)

- **Matching is on tokens.**
  - `prefix_rule(pattern=[...])` matches the command's first tokens.
  - A position may be a list of alternatives. The probe accepted
    `["agentbus", "--project", "agent-bus-monitor", ["verdict", "report", "status"]]`.
  - Trailing arguments are free.
  - `match` / `not_match` examples are checked when the file loads, so a rule carries its own test.
- **What a rule never sees** (Codex's on-request prompt template):
  - Rules are evaluated per segment of `&&`, `||`, `;` and `|`.
  - A command with redirection, `$(...)`, backticks, an environment assignment (`FOO=bar cmd`) or
    a glob is not evaluated, so it asks as today.
  - Today's calls defeat matching in three ways:
    - the verdict and status calls are chained with `git diff` and `git show`;
    - three verdict texts carry backticks inside double quotes (bash runs those as command
      substitution, so they are a quoting bug as well);
    - every `go test` has the env prefix.
- **A rule sees neither the working directory nor the flags after the prefix.**
  `["agentbus", "run", "--cap", "--", "go", "test"]` also allows
  `go test -exec 'sh -c …'` (probed: `decision: allow`), `-toolexec`, and `-o` or
  `-coverprofile` to any path.

## 4. Options

### A. The bus verbs only, through one agentbus-owned rules file (recommended)

- **The rule, one per project and role** (probed with `codex execpolicy check`, 0.169):

  ```
  prefix_rule(
      pattern = ["agentbus", "--project", "<p>", "verdict", "--as", "<role>"],
      decision = "allow",
      justification = "<role>'s own verdicts (codex-auto-approve)",
      match = [["agentbus", "--project", "<p>", "verdict", "--as", "<role>", "--subject", "s", "coder", "approve", "ok"]],
      not_match = [["agentbus", "--project", "<p>", "verdict", "--subject", "s", "coder", "approve", "ok"],
                   ["agentbus", "--project", "<p>", "verdict", "--as", "coder"],
                   ["agentbus", "--project", "<p>", "deliver"]],
  )
  prefix_rule(
      pattern = ["agentbus", "--project", "<p>", ["report", "status"], "<role>"],
      decision = "allow",
      justification = "<role>'s own reports and status (codex-auto-approve)",
      match = [["agentbus", "--project", "<p>", "report", "<role>", "hi"],
               ["agentbus", "--project", "<p>", "status", "<role>", "idle"]],
      not_match = [["agentbus", "--project", "<p>", "report", "master", "x"],
                   ["agentbus", "--project", "<p>", "status", "coder", "done", "x"]],
  )
  ```

  - **Every allowed call names its writer in the pattern.** `report <agent>` and `status
    <agent>` take their author as the first positional argument, and a prefix rule leaves
    trailing arguments free. r1's open prefix let `report master …` run with no prompt
    (foureyes). r2's `verdict` prefix stopped at the verb, and a verdict's author comes from the
    environment (`AGENT_BUS_AGENT`), which no pattern sees. So any other Codex role launched on
    this host would have matched it with its own verdicts (reviewer-codex r2).
  - **`verdict --as <a>`**, new, optional, accepted only as the first argument after the verb:
    - it asserts the writer;
    - it must equal `AGENT_BUS_AGENT`, or the verdict is refused (exit 2) before any read;
    - it passes the caller binding below;
    - without it, a verdict is unchanged, and matches no rule, so it asks as today.
  - **Probed:**
    - `report master x`, `status coder done x`, and `verdict` without `--as` match nothing;
    - `report <role> hi`, `status <role> idle` and `verdict --as <role> -s s coder approve ok`
      are `allow`;
  - So another Codex role matches only by naming reviewer-codex, and the caller binding refuses
    that.
- **The name bound to the caller** (r3). A pattern sees tokens, not who runs them, and a
  reviewer-only `CODEX_HOME` would move Codex's login, sessions (token attribution) and model
  cache with it. So `agentbus` itself refuses the three verbs for a rules role written by someone
  else:
  - **Which names:** the roles whose profile has `reviewer_rules = "on"` in the effective
    `roles.toml` (today `reviewer-codex`), the same list the launch writes files for.
  - **The check:** `report <a>`, `status <a>`, and `verdict --as <a>` (or with `AGENT_BUS_AGENT=<a>`), where
    `<a>` is such a role, run only when the caller is proven to be `<p>/<a>`:
    the **holder** proves it. No broker key is read for the proof.
  - **The holder's proof** is `holderSelf(ctx, p, a)`, the check `statusIdent` already makes,
    run for all three verbs.
    - It lists the project's terminals on its holder (`holder.NewHost(p, …).List`, the
      `identTerms` seam).
    - It answers yes when an alive terminal named `<a>` has a spawned program whose `PID` and
      `PIDStart` (from the holder, `termhost.Term`) are an ancestor of this process
      (`dispatch.AncestorAmong`, then `dispatch.ProcStart` equal to `PIDStart`).
    - `AGENTBUS_TERM_ID` is not needed and not trusted.
  - **Why an agent cannot forge it.** Every route is closed:
    - **Becoming a descendant of reviewer-codex's terminal:** it would have to start or type into
      it. The holder refuses `start`, `submit` and a typing `attach` to any peer inside an
      agent's terminal (`holder/server.go`, `InTree` on the socket's peer credentials,
      `CodeInTree`).
    - **Starting its own terminal named `<a>`:** refused by the same rule.
    - **Writing `{p}:agents`:** the proof never reads it.
    - **Under `broker.acl = "on"`:** the proof reads no broker key, so the reviewer user's denied
      `SCAN` cannot stop it.
  - **What this leaves:**
    - The person's own shell, outside every agent's tree, can start a terminal. That is the
      person, as today.
    - A process the reviewer's own terminal runs is the reviewer, which is the point.
  - **Otherwise refused**, exit 1, naming the role and "only <a>'s own session writes as <a>":
    no ancestry, an unreadable one, or another agent's. It fails closed: an unproven reviewer
    call then fails instead of running, and the reviewer can still ask through the guardian.
  - Every other name is unchanged: no caller check is added for master, coder or the person.
  - Option: a third rule for the read verbs `thread`, `gate`, `verdicts` and `board`, about 10
    of the bus calls. They write nothing.
- **Where it lives:** `$CODEX_HOME/rules/agentbus-<project>.rules` (`~/.codex` by default).
  - The launch of a role on a Codex profile with `reviewer_rules = "on"` writes it. This is a new
    Codex option in `rolecfg/config.go`, beside `network`.
  - The file is replaced whole on every launch and comes from a Go template, so it is versioned
    and tested. The launch never touches `default.rules`.
  - The launch notice names the file.
  - `roles doctor` lists it under saved permissions, as agentbus's own, not as the person's.
- **Rejected placement:** a project `.codex/rules/` in the repository.
  - A PR could edit it, and the reviewer reads untrusted PR content.
  - After codex-sandbox-network step c, the reviewer's working directory is an empty sandbox
    directory, so that layer would no longer load.
- **The reviewer's side** is one paragraph in the `agent-bus` skill's reviewer section, written in
  the same build:
  - one bus command per call, never chained;
  - `--project <p>` written out;
  - message text in single quotes, never with `$(...)` or backticks;
  - the head sha written literally (it already is);
  - `verdict --as <role>` written first after the verb.
- **Gain:** about 35 of the ~60 escalations stop asking, about 45 with the read verbs.
- **Risks:**
  - These commands run outside the sandbox. That is no wider than today, where the guardian
    approves them outside the sandbox anyway.
  - Trailing arguments are free. Today `agentbus` has no connection or credential flag (no
    `--url` in `cmd/agentbus`). A future one would let an allowed verb choose its broker user, so
    a `not_match` example with it, and a test that fails when `cmd/agentbus` gains one, keep the
    rule honest.
  - The file sits in the user layer, so every Codex session of the person on this host matches
    it, not only the reviewer's, and any other Codex role launched here. A match alone writes
    nothing: every allowed call names the role (`report <role>`, `status <role>`,
    `verdict --as <role>`), and the CLI refuses that name from any process that is not that
    role's session (§4 A, caller binding). Another role's own verdicts match no rule and ask as
    today. What stays open is what any process of the person can do today: run
    `agentbus` itself, outside Codex, with a prompt-free shell.
  - **The rule is temporary.** Once reviewer-acl (b) and network (c) land, the bus calls run
    inside the sandbox as `rev:<p>:<role>` with no prompt, and this allow would only take them
    out of the sandbox. Outside it, the process can read the `agent` password file, which is
    the wall reviewer-acl §5 relies on. Step c's build therefore deletes the file and the
    option.

### B. A, plus `go test`

- **The rule:** `["agentbus", "run", "--cap", "--", "go", "test"]`. It cannot be written as is:
  the env prefix stops evaluation, so the build would need a test-broker flag on `agentbus run`
  (for example `--test-redis <url>`, refusing the production broker's address).
- **Risk, high:**
  - The PR's own test code runs outside the sandbox with the person's full rights (push
    credentials, `~/.config/agentbus` password files, the production broker), and nobody looks
    first.
  - Flags after the prefix (`-exec`, `-toolexec`, `-o`) run or write anything (§3).
  - The guardian does not read test code either. What is lost is its look at the command line:
    a wrong directory, a wrong broker, an `-exec`.
- **Gain:** 6 escalations a day.
- **Not recommended.**

### C. A dedicated verb for a review's checks (later, if B's prompts matter)

- **The verb:** `agentbus review-check <worktree> [packages…]`, allowed by one rule. It owns
  every part a prefix rule cannot check:
  - the worktree must be under the checkout's `.worktrees/`;
  - a disposable broker is started on a socket in a fresh `mktemp -d` and stopped after;
  - `-exec`, `-toolexec`, `-o` and `-coverprofile` are refused;
  - the caps of `agentbus run --cap` apply.
- **Gain:** it removes the go test and broker escalations (~17).
- **Cost:** new code.
- **Risk:** the test code still runs unsandboxed, as in B. Only the command line is made safe.
- Spec it only if the person wants those prompts gone too.

### D. `approval = "never"` or `--approve-for-me`

- These are refused:
  - `never` with a read-only sandbox makes every bus call fail;
  - `--approve-for-me` brings workspace-write in the checkout, which is codex-sandbox-network's
    rejected option C;
  - bounded-auto refuses both.

## 5. Consistency

- **bounded-auto:**
  - A's allows match no danger entry (§3.3).
  - The launch already needs a relaxation for `auto_review`, and A changes nothing there.
  - The fingerprint includes the new option, so turning it on voids an existing relaxation, as
    intended.
- **reviewer-acl and codex-sandbox-network:** A is the stop-gap until (b) and (c), and (c)
  removes it (§4 A). Neither B nor C conflicts with the ACL user, but both run outside the
  sandbox, where its password wall does not hold.
- **Security review:** the security role reviews the build, as the person asked for
  codex-sandbox-network.

## 6. Build (option A), one PR, owner coder

- `rolecfg`:
  - the option `reviewer_rules` (`on`/`off`, Codex only);
  - the template with its `match` / `not_match` examples, the role's name pinned in the second
    rule;
  - the whole-file write at launch, the file mode set to 0600;
- `cmd/agentbus`: `verdict --as <role>` (first after the verb, equal to `AGENT_BUS_AGENT`);
  the caller binding of `report`, `status` and `verdict` for the rules roles
  (§4 A), through the holder's proof (`statusIdent`'s check, factored into `holderSelf` for all three verbs), refused before any write;
  - the launch notice.
- `roles.toml`: `reviewer_rules = "on"` on `codex-review`. A `roles.toml` change runs the release
  gate (`AGENTBUS_RELEASE_GATE=1`) before the challenge.
- **Tests:**
  - the file's exact text for a project;
  - `codex execpolicy check` is not run in the suite (no Codex in CI), so the template's own
    `match` / `not_match` lines are the test Codex runs at load;
  - the written file's `not_match` lines include another agent's `report` and `status` (master,
    coder), a `verdict` without `--as` and with `--as coder`, and `deliver`; its `match` lines
    the role's own;
  - `verdict --as`: refused when it differs from `AGENT_BUS_AGENT`, or when it is not the first
    argument after the verb; a verdict without it behaves exactly as today;
  - the holder's proof, with a fake holder (`identTerms` seam) and a faked process chain:
    - a snapshot in `{p}:agents` naming the caller's pid as reviewer-codex's does not pass;
    - a terminal named reviewer-codex whose program is not an ancestor does not pass;
    - a matching pid with another start time does not pass;
    - a holder error refuses;
    - no broker read is made for the proof, so it passes the same under the reviewer ACL user;
  - the holder refuses `start` and `submit` from inside an agent's terminal (already tested:
    `holder/e2e_test.go`, the in-tree case: an agent's grandchild is refused Start, Close, Submit
    and an attach that types);
  - the caller binding, with a faked ancestry: `status reviewer-codex …`, `report
    reviewer-codex …` and `verdict --as reviewer-codex …` are refused from no
    agent, from `coder`'s session and when the ancestry is unreadable, and nothing reaches the
    broker; they pass from reviewer-codex's own session, and `status`'s first call passes on
    the terminal proof; `status coder …` and `report master …` keep today's behaviour;
  - a second launch replaces the file byte for byte;
  - `default.rules` stays byte-identical;
  - a profile without the option writes nothing;
  - a test fails if `cmd/agentbus` gains a connection flag (§4 A).
- **Skill:** the reviewer paragraph (§4 A).
- **Operator-note fragment** `docs/operator-notes.d/codex-auto-approve.md`: "reviewer-codex's
  verdict, report and status calls run without an approval through
  `~/.codex/rules/agentbus-<project>.rules`, written at launch; agentbus never edits your
  `default.rules`."

## 7. Questions for the person

- **Q1. Which option?**
  - Recommended: A, with the read verbs.
  - B is not recommended.
  - C is a later spec if the test and broker prompts still bother you.
- **Q2. Your saved Codex allows** (§2): remove lines 1 (`agentbus`), 52 (`git push`), 100, 121
  and 122 (`git merge`, `add`, `commit`), 14 (`redis-cli -p 6380`), 19 (`docker compose exec`)
  and 44 (`ssh`) from `~/.codex/rules/default.rules`?
  - Recommended: yes. Today they let reviewer-codex push, deliver and write the production broker
    with no prompt.
  - It is your file; agentbus only lists it.
