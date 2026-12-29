# The push lock: a role that does not deliver cannot push by habit (push-lock)

- Status: draft r1, not built. Two questions open for the person (§9). The acceptance tests are
  written once they are answered, since both answers change them.
- Asked by the person, `1798571528997-0` (spec 2 of that message only), with their rule of
  `1798572981139-0`: no added burden for the end user, no harm to adoption.
- Base read: `48bd15fec`. Idea seen in OpenFactory (AgentlyLabs, MIT). This design is our own and
  copies no code.
- Outside this spec: the per-project Claude config folder (set aside), the broker rework.

## 1. The problem

`guardrail-push-deny` stops a direct push by matching the text of a command, inside the client's own
session. `git -C <dir> push`, `sh -c`, a full path to git and an alias pass, and codex and kimi-cli
get no deny at all (`docs/operator-notes.d/guardrail-push-deny.md`, `rolecfg/pushdeny.go:11-23`).

The lock moves the refusal into git. Whatever spells the command, git itself reads the rule.

**It stops an agent that forgets, not one that unsets the variables.** It is no security boundary. The
forge's own branch rules remain the only one.

## 2. What the person sees

Nothing to install, answer or configure. The lock comes with the next launch of each agent.

- An agent of a role without `delivers = true` that pushes to the project's repository gets:

  ```
  fatal: '/dev/null/agentbus-push-lock/this-role-does-not-push/ask-master-to-deliver' does not appear to be a git repository
  ```

- Fetch, pull, commit, branches, worktrees and `gh pr view` work as before.
- master and docs push as before. So does the person, in any terminal of their own.
- One case changes for the person: a push they type inside a locked agent's client (Claude Code's
  `! git push`) is refused too. Their own terminal is not.
- The launch prints a line only when a remote could not be locked (§3.4). A complete lock is silent.

## 3. The design

One new module in `rolecfg`, with two operations:

- **apply**: given the launch folder and an environment, return that environment with the lock added,
  the rules it added, and the remotes it could not lock;
- **strip**: given an environment, return it without any lock agentbus added.

Everything below is behind those two.

### 3.1 Who is locked

`LaunchProfileResume` (`rolecfg/launch.go`) is the one path to every agent agentbus starts: fresh,
resumed or on a swapped profile (`cmd/agentbus/roles.go:132-141`). It first **strips**, for every role, then **applies** when all of these hold:

| Condition | Why |
|---|---|
| the role is not `delivers = true` (`Manifest.Delivers`, `rolecfg/toolrules.go:376`) | master and docs push |
| at least one role of the manifest is `delivers = true` | an older or hand-made `roles.toml` without the field would lock its master too, and leave the project with nobody who can push |
| the lock is on (§9, question 2) | the way out |
| the client is one the lock was proven on (§3.5) | a client that drops part of the variables breaks every git command |
| the launch folder is a git repository with a remote | else there is nothing to lock |

`Delivers` reads the boolean `delivers` of the role's table and nothing else: a name that is no role
gives false. `roles.toml` at the base sets it for `master` (line 250) and `docs` (line 417) only.

Strip runs for delivering roles too, because the environment is inherited: a service or a holder
started from a locked agent's terminal would hand the lock to master. The holder strips it as well when
it starts a terminal (`holder/server.go:552` begins from its own `os.Environ()`).

### 3.2 The rules

The launcher appends to `GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_<n>` and `GIT_CONFIG_VALUE_<n>`, after any
entries already there. A `GIT_CONFIG_COUNT` git itself would refuse (`abc`) is left untouched, with no
lock and one line that says so.

Each rule is `url.<target>.pushInsteadOf = <spelling>`, where `<target>` is the path of §2. `/dev/null` is a
file, so nothing can ever be created below it. The target holds no space, because tools that read
`git remote -v` split on spaces.

For each remote of the launch folder, `<spelling>` is:

1. its `url` exactly as the config holds it. Git matches that raw text: a rule on the expanded form
   misses a remote written with the person's own `insteadOf` alias (P7);
2. the usual spellings of the same repository, each ending in `.git`:
   - a hosted one: `https://<host>/<owner>/<repo>.git`, `ssh://git@<host>/<owner>/<repo>.git`,
     `git@<host>:<owner>/<repo>.git`;
   - a local one: the absolute path and its `file://` form.

Host, owner and repository come from `forge`'s parser (`forge/forge.go:75`). It drops user info and the
port, and trims `.git`: `ssh://git@h:2222/o/r.git` gives `h`, `o`, `r`.

A rule is a prefix. This is why a spelling without `.git` is never added by us: `https://h/o/r` would also
catch `https://h/o/r-docs.git` (P6). When the project's own remote is written without `.git`, its rule
is still needed, and a push to a repository whose URL begins with the same text is then blocked too.

### 3.3 A remote with its own pushurl

Git ignores `pushInsteadOf` for a remote that has a `pushurl` (P4). `insteadOf` does apply to it (P5), but
it also applies to a fetch. So:

- the `pushurl` ends in `.git` and is no prefix of any remote's `url`: add `url.<target>.insteadOf = <pushurl>`. This
  is the common case, fetch over https and push over ssh. Its one side effect: fetching by that
  exact URL, instead of by the remote's name, is refused;
- otherwise (typically a `pushurl` equal to the `url`): no rule, and §3.4 reports it. A rule here would
  break fetch.

### 3.4 The check at launch

After building the rules, the launcher asks git, with that environment, what it would do:

- `git remote get-url --push --all <remote>`: every line must start with the target. A remote that fails is
  reported in one line: `note: a push to <remote> is not locked for <role>: <reason>`. This also catches what no
  rule can foresee, such as a rule of the person's on the exact same URL, which wins (P8);
- `git remote get-url <remote>`: must be the same as without the lock. If it is not, the `insteadOf` rule
  of §3.3 is dropped and the remote is reported.

These calls are local and contact nothing. A failure or a 5 second timeout gives no lock and one line.
**The lock never stops a launch.** A URL is printed without its user info.

### 3.5 Each client

| Client | The variables reach its shell | Rule |
|---|---|---|
| Claude Code 2.1.358 | yes (P10) | locked |
| codex 0.180.0 | yes by default; **no** with some policies of the person's own config (P11) | locked, and see below |
| grok | yes (P10) | locked |
| agy | yes (P10) | locked |
| kimi-cli 2.11.0 | not shown: no active subscription on this host | not locked until the probe passes; its launch note stays |
| another adapter | not shown | not locked; one line |

**codex.** With `shell_environment_policy.ignore_default_excludes = false`, codex drops every variable whose
name contains `KEY`. `GIT_CONFIG_COUNT` survives without its keys, and **every git command fails** (P11). So
the launch also passes the full set as
`-c shell_environment_policy.set.GIT_CONFIG_COUNT="…"` and one `-c` per key and value. Codex applies `set` after
its filters, and the dotted form keeps the person's own `set` entries (P12). With an `include_only` list
the lock is dropped whole, and git keeps working.

The current note that a push "is not denied for codex" is no longer printed when the lock holds.

### 3.6 What stays

The denies of `guardrail-push-deny` stay as they are, as the second layer. The refusal of `agentbus deliver`
for other roles stays too: it runs before any git call (`cmd/agentbus/deliver.go:220`).

## 4. deliver, promotion and the merge queue

- **deliver** holds the only `git push` agentbus runs: `cmd/agentbus/deliver.go:566`. Search: `git grep -n -E
  '"push"|git push|"send-pack"' 48bd15fec -- '*.go' '*.sh' scripts setup.sh`, tests excluded. The other hits are data
  or text: `broker/change.go`, `bus/audit.go`, `bus/relay.go`, `economy/class.go`, `rolecfg/dangerous.go`, `rolecfg/pushdeny.go`, and
  deliver's own audit lines. Only master, docs or the person run it, none of them locked.
- **promotion** is master's own `git push` (`skills/agent-bus-master/SKILL.md:1154`). Not locked.
- **the merge queue** reads through `gh` and fetches (`mergequeue/forge.go`, `mergequeue/ci.go`, `mergequeue/conflict.go`). It pushes nothing.
- `gh pr list` in this repository returns the same row with and without the lock (P9).

## 5. What it does not cover

Each of these is stated in the docs, in these words or shorter:

- an agent that unsets the variables, or runs `env -i git push`;
- a spelling not in §3.2: user info in the URL, an explicit port, other capitals, an ssh host alias, no
  `.git`;
- a remote added or changed after the launch, until the next launch;
- a write through the forge's API (`gh api`, `gh pr merge`), which is no git push;
- an observer's session, which agentbus never launches (`rolecfg/observer.go:10-15`);
- a tool that sets its own `GIT_CONFIG_COUNT` over ours: its command runs unlocked, and git still works.

## 6. Why not a pre-push hook

| | `pushInsteadOf` (chosen) | hook through `core.hooksPath` | hook through `hook.<name>.command` |
|---|---|---|---|
| git 2.43 | works | works | ignored: the push passes |
| git 2.98 | works | works | works |
| other spellings, `pushurl` equal to `url` | pass | caught | caught |
| `git push --no-verify` | still blocked | passes | passes |
| the project's own hooks | untouched | **all replaced**: a refusing `pre-commit` no longer ran | untouched |
| pushes to other repositories | untouched | run our program each time | run our program each time |

`core.hooksPath` would silently disable the hooks of every project that has them, so it is out. The other
form is clean, but only on a recent git, and its gain is spellings an agent does not type by habit. It
can be added later behind the same module, if §3.4's notes show a real need.

`GIT_CONFIG_PARAMETERS`, one variable with no `KEY` in its name, also works (P13). Git does not document it, so
it is not used.

## 7. Evidence

Probes of 2026-12-29 on throwaway repositories, git 2.98.0 on this host and git 2.43.7 in a disposable
container. Same result on both unless said.

| | Probe | Result |
|---|---|---|
| P1 | plain, `git -C`, `sh -c`, full path, alias, `-f`, `--no-verify`, the exact URL | all refused, exit 128 |
| P2 | fetch, `ls-remote` | work |
| P3 | push to another temporary repository | works |
| P4 | remote with a `pushurl` equal to its `url` | the push passes |
| P5 | different `pushurl`, plus an `insteadOf` rule on it | push refused, fetch works |
| P6 | rule on a URL without `.git`, push to `o-docs.git` | refused: the prefix matches too much |
| P7 | remote written `gh:o.git` through an `insteadOf` alias | passes with a rule on the expanded URL, refused with one on the raw text |
| P8 | the person's own `pushInsteadOf` | shorter than ours: ours wins; the exact same text: theirs wins |
| P9 | `gh pr list` with the lock | same output (2.98 only) |
| P10 | one turn of each client running `git remote get-url --push origin` | the lock shows in Claude Code, codex, grok and agy; kimi could not run |
| P11 | codex, `ignore_default_excludes=false` | `error: missing config key GIT_CONFIG_KEY_0`, `fatal: unable to parse command-line config` |
| P12 | codex with `shell_environment_policy.set.*` | locked under `ignore_default_excludes=false` and `inherit="core"`, the person's own `set` kept; under `include_only`, unlocked and git works |
| P13 | `GIT_CONFIG_PARAMETERS` | refused, also with an extra `git -c` |
| P14 | entries of the person's before ours in `GIT_CONFIG_COUNT` | both apply |

**Does a role that does not deliver push today?** None is told to: the only `git push` in `roles/` and `skills/` is
in lists of forbidden commands and in master's promotion (`git grep -n 'git push' 48bd15fec -- roles skills`). The
decision of 2026-11-02 says no other role pushes. In this host's Claude Code transcripts that remain,
every push that reached a remote came from master or the release session. Codex and grok sessions, and
other people's projects, were not searched.

## 8. Tests

The acceptance tests go through the launcher, with a stand-in client that runs git against local bare
repositories. They cover:

- refused: plain push, `git -C`, `sh -c`, full path, alias, exact URL, the other listed spellings, a different
  `pushurl`;
- working: fetch by remote name, a push to a temporary repository, a push by a delivering role;
- reported at launch: a `pushurl` equal to the `url`, a same-length rule of the person's;
- the environment: existing `GIT_CONFIG_COUNT` entries kept, a relaunch adds no second copy, a delivering
  role started from a locked environment is unlocked, and so is a terminal the holder starts;
- no deliverer in the manifest: no lock;
- codex's arguments carry the same set as the environment;
- property: for any existing entries and any remotes, git parses the environment and every fetch URL is
  unchanged.

Tests that need a git feature run on the oldest git the project supports as well as the host's.

## 9. Questions for the person, one at a time

**Question 1. Should the lock also refuse feature branches?** Today only pushes to the base and to `main`
are denied. Git cannot tell branches apart here: the lock is all or nothing.

- **A (recommended): refuse every push.** It matches the decision of 2026-11-02, and no role here
  pushes branches. Consequence: a person whose own team lets a coder push its branches must turn the lock off.
- B: do not build it. The current text denies stay, with their gaps.

**Question 2. What is the way out for someone whose team works differently?**

- **A (recommended): a setting, `delivery.push_lock`, on by default**, for the machine or one project, changed by
  the person only, like `review.depth`. Nobody has to see it, and a blocked team has one switch.
- B: no setting. Simpler, but a team that needs branch pushes has no way out short of `delivers = true`,
  which also grants `agentbus deliver`.
- C: a setting, off by default. No risk for existing users, and almost nobody gets the protection.
