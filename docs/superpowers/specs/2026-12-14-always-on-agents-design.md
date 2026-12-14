# Always-on agents: four items read against this bus (always-on-agents)

Status: design note r3, for review. Base: origin/dev `99c5bc64`. Nothing here is built.
r2, reviewer-codex's reject of r1 (verdict on `dnkp92cumym9`): §4.2 c said the `PreCompact` hook
cannot slow a compaction. It runs before it, so it delays it by its own run time; the guarantee is
now a bound (5 s), with what a timeout costs. foureyes' two notes on r1 (verdict on
`dnkp928t8sna`) are in §1.5.
Security's reject of r1 (verdict on `dnkp92fok20w`): S1, `internal/scrub` is a repository scan
with no runtime code, so it cannot be the control on a posted tool input; §2.3 names the runtime
redactor and what form A's post holds. S2, the `PreCompact` line is built from fields agents
write; §4.2 c prints only fields that pass their format. Its note on the later spec is in §2.4.
r3, reviewer-codex's reject of r2 (verdict on `dnkr0gopiezs`): §4.2 c's "bounded below" read as a
lower bound; it now says at most 5 s. foureyes' note on r2 (verdict on `dnkr0gqekf1y`) is in §2.3:
busmon already removes control and format runes.

Source: the person's typed directive, bus entry `1797275456769-0`, full text in
`/data/projects/agent-bus-monitor-doc/directive-always-on-agents.md` (four items from Anthropic's
"Building always-on agents"; "Context economy stays the first priority"). Relayed by master, cmd
`1797275496011-0`, tracked request `always-on-agents-spec`.

The article: <https://claude.com/blog/building-always-on-agents> (2026-11-13), read on 2026-12-14
through a page summarizer, so its quotes below are near-verbatim, not checked character by
character. Every external fact in this note carries its page and one of two marks: **read** (read on
the page on 2026-12-14) or **not confirmed** (from memory, or the page did not say).

| Item | Kind | Result in one line | Section |
|---|---|---|---|
| 1 Wake batching | design | one new rule in `Decide` and one setting; the collapse stays where context-economy left it | §1 |
| 2 Deferred approvals | study | the article's mechanism does not apply to an interactive pane; two other forms do, and the one that grants anything needs the person-only proof pattern | §2 |
| 3 Credential proxy | study | feasible and worth it for the forge only; not feasible on documented ground for the subscription logins; worth nothing while an agent can read the credential file | §3 |
| 4 Stable context | design | the client already orders stable-first; three things are ours: one launch flag to probe, a `PreCompact` hook, a launch-stability test | §4 |

What this note extends in the merged context-economy spec
(`docs/superpowers/specs/2026-12-14-context-economy-design.md`): item 1 extends §3 ("the number of
wakes", rank 3) and sits beside §11.2 B; item 4 extends §10 (role prompts, the harness audit) and
§11.1 (the boot). §8.2 is not reopened: nothing is collapsed, for the reason it gives, and its
question 5 stays with the checkpoint.

## 1. Item 1: wake batching

### 1.1 What the dispatcher does today

| Fact | Where |
|---|---|
| A pass runs every 5 s, or at once when a cmd is added (one-slot signal, so a burst gives one extra pass) | `dispatch/loop.go:134`, `:353-403` |
| One wake line covers everything waiting: its count is `Obligation.Size()`, pending plus unread | `dispatch/loop.go:901`; `bus/obligation.go:173` |
| After a wake, no second wake for 60 s (`Retry`), in `Decide` rule 5 and again in the fenced `reserveWake` script, on Redis time | `dispatch/decide.go:235`; `dispatch/loop.go:132`; `bus/dispatchkeys.go:107-117` |
| An agent that is working, busy, not ready or focused is not woken; the first pass that finds it idle types one line for all that accumulated | `dispatch/decide.go:283-298` |
| `Decide` already has the age of the oldest waiting entry, from its id | `dispatch/decide.go:144` (`OldestAge`) |
| An entry with `wake=no` never wakes | `bus/obligation.go:190-193` |
| No rule looks at who wrote an entry: `grep -n "human\|Human" dispatch/decide.go bus/obligation.go` at `99c5bc64` returns nothing | |
| No setting delays a wake to group entries: `grep -n -o 'Name: *"dispatch\.[a-z_.]*"' config/keys.go` at `99c5bc64` lists 34 names, none for it; `dispatch.person_quiet` (3 s) defers a wake only while the person types in that pane | `config/keys.go:634`; `dispatch/hostruntime.go:60` |

So batching exists in two cases and is missing in one. Entries that arrive while an agent works are
already one wake. Entries that arrive after a wake and before the drain are already one drain. The
missing case is the idle agent: the first entry wakes it within a pass, it drains one entry and
starts a turn, and the entries that follow seconds later (a verdict then its report, a directive
then its correction, three notices to master) each cost another wake when that turn ends.

### 1.2 The rule

One setting, `dispatch.wake_settle` (a duration, read by dispatch, proposed 30 s, 0 turns it off,
the registry refuses more than 2 minutes), and one rule in `Decide`, placed after rule 5 and before
rule 6:

> When the oldest waiting entry is younger than `wake_settle`, and no waiting entry is the
> person's, do nothing this pass.

- It is a fixed window from the oldest waiting entry, not a sliding one. A sliding window (wait
  until nothing has arrived for 30 s) lets a steady sender hold a wake back without limit. The fixed
  one delays a wake by at most `wake_settle` plus one tick (5 s), whatever arrives.
- It writes no wake record and counts no try: a settling pass is the same as a pass that found
  nothing. The retry window, the tries and the escalation ages (10 minutes and up) are untouched.
- It reads the age from the entry's id against Redis time, as rule 8 does. No host clock.
- An agent that finishes a turn with entries older than the window is woken at once, as today. Only
  an idle agent's first entry waits.
- The auto-pop start (`dispatch/decide.go:181-183`) stays before it: a role that must be launched
  takes longer than the window to boot, and entries accumulate meanwhile.
- The person's entries skip the window. `OwedEntry` gains `Human`, read from the same field the
  drain reads (`bus/stream.go:349`); today it carries the id, type, sender and a verdict's decision
  only (`bus/obligation.go:151-154`).

| Guarantee | Depends on | Not covered, with its test |
|---|---|---|
| this rule delays no wake by more than `wake_settle` + one tick | the dispatcher running; the registry's 2-minute ceiling | a dispatcher that is down wakes nobody, as today (no new test); a setting above the ceiling is refused (test) |
| the person's entry is never delayed by it | the entry's `human` field | an agent entry that carries `human` unproven also skips the window: the effect is today's immediate wake, nothing more (test: a forged `human` entry wakes at once and changes no other rule) |
| nothing is hidden or acknowledged | the rule only postpones the wake line; the drain is untouched | three entries in the window give one line whose count is 3, and the drain prints three (test) |
| no agent can hold back another's wake | the window is fixed from the oldest entry | an entry every 5 s for 5 minutes gives a wake at 30 s, then one per retry window (test) |

### 1.3 Superseded revisions

The directive's "superseded revisions collapsed" is context-economy §8.2. It stays as that spec
left it: nothing is collapsed, because no entry is bound to its sender, and the question is number
5 of its checkpoint. Batching needs no collapse and gives none: it changes when the line is typed,
never what a drain prints.

### 1.4 What it saves, and how to know

Not measured. Each wake avoided is one turn avoided, and a turn's first request reads the whole
standing context (context-economy §1, §2.1). The upper bound is computable from the bus history
without any session log: for each agent, group its wake-relevant entries by gaps under the window;
wakes minus groups is the most that can be saved. `agentbus economy` (context-economy step 1)
should print that count for 30, 60 and 120 s beside its wake counts; the default is chosen at the
checkpoint from it.

The cost is latency: up to 35 s on each hop of a review round that reaches an idle agent.

### 1.5 Step

One PR: the setting, the rule, `OwedEntry.Human`, the four tests above, the operator note fragment.
`dispatch/decide.go` is pure over its input, so the tests need no broker. Default off until the
checkpoint answers question 1. The setting is a new registry entry, so the settings goldens' count
moves by one: the PR says so and is tested on the merge result when another open PR adds a setting
(the red `dev` of #1153 beside #1147, repaired by #1154).

The two counts this note asks of `agentbus economy` (the batching bound above, and §4.2 a's
first-request write and read) are no step of this note. Context-economy's step 1 is in review:
they are a follow-up to it, named there.

## 2. Item 2: deferred approvals (study, no build)

### 2.1 What the article describes, and where it applies

The article: "When a call is deferred, the run ends and the session is saved mid-call"; the answer
"starts a new run, which resumes the saved session with the user's input". In Claude Code this is
the `PreToolUse` hook's `permissionDecision: "defer"` (<https://code.claude.com/docs/en/hooks>,
read):

- honoured "only in non-interactive mode with the `-p` flag, and only when Claude makes a single
  tool call in the turn"; an interactive session "logs a warning and ignores the hook result";
- the turn ends with `stop_reason: "tool_deferred"`; `claude -p --resume <session-id>` with no
  prompt fires the hook again for the same call, which then allows or denies; no timeout;
- `-p --resume` does not restore the permission mode, `--settings` or `--mcp-config`.

**It does not apply here as written.** Every agent of this bus is an interactive session in a
terminal the holder hosts (decision 2026-11-15, herdr exit); the launch builds `claude --model …
--settings … --append-system-prompt …` with no `-p` (`rolecfg/launch.go:305-338`). Moving roles to
headless runs is another architecture (no pane, no `agentbus screen`, no typed wake line) and is
not proposed.

### 2.2 What this bus has today

| Fact | Where |
|---|---|
| Any agent may open an ask, as itself only, one open at a time; it is then declared `waiting` | `cmd/agentbus/askcmd.go:117-145`, `:102`; `bus/asks.go:286-287` |
| The person's answer is written by a caller that is not an agent (env and ancestry refused) and arrives as a `reply` entry, `human=yes typed=yes`, addressed to the asker; the dispatcher wakes for it like any entry | `cmd/agentbus/askcmd.go:200-206`; `bus/asks.go:320-363`, `:561-566` |
| A blocked pane is detected from the screen; Claude's pattern covers its question menu, and "a permission menu has no captured screen yet: its source is the Notification hook (step 2c)". Nothing sets `Observation.Hook`: `grep -rn 'Hook = \|Hook: *true\|HookSince =' --include='*.go' .` minus tests at `99c5bc64` returns nothing | `agentstate/clients/claude.toml:20-22`; `agentstate/blocked.go:101-106` |
| A blocked pane rings the desktop once per episode after 30 s, with no detail, and writes no bus entry | `dispatch/promptnotify.go:58-147`; decision 2026-10-27 prompt-notify |
| The launch sets four Claude hooks (SessionStart, UserPromptSubmit, Stop, SubagentStop). `PreToolUse`, `PermissionRequest`, `Notification`, `PreCompact` are not used | `rolecfg/launch.go:772-778` |
| Only Claude Code is resumed by the launcher; the other four clients start fresh | `rolecfg/clients.go:21-33`; `rolecfg/launch.go:563-564` |
| Relaunching a parked agent when an entry arrives is specified, not built: `grep -n 'park' dispatch/decide.go` at `99c5bc64` returns nothing | cleaning-up-agents §5, its Q7 |
| `{p}:asks` is writable by every agent; a person's yes that code honours lives in a person-only kind (`mergeyes:*`, `drainyes:*`, `installyes:*`, `retroyes:*`, `promoteyes:*`), written by busmon | `bus/acl.go:44`, `:54-58` |
| `broker.acl` is `off` by default; with it off every process is the default broker user | `config/keys.go:801`; `bus/password.go:23-35` |

### 2.3 Three forms that fit an interactive pane

`PermissionRequest` "runs when Claude Code is about to ask you for permission to use a tool",
interactive sessions included; it returns allow (with `updatedInput`) or deny (with `message`), or
nothing, and then the terminal prompt appears as today. A command hook's default timeout is 600 s,
set per hook; the page states no maximum. It cannot override a deny rule (same page, read).

| Form | What happens | Grants anything | Agent blocked |
|---|---|---|---|
| A. Tell | the hook posts what is asked (role, tool, and one redacted line of its input, below) to For you and returns nothing; the person answers in the pane | no | yes, as today |
| B. Hold | the hook posts the same, waits for the person's yes or no up to its timeout, returns it; on timeout returns nothing and the terminal prompt appears | yes | yes, at the hook |
| C. Deny and retry | the hook posts the same and denies with "asked the person, ask `<id>`: end your turn"; the answer wakes the agent, it retries, and the hook finds the yes for that exact call | yes | no: this is the article's deferral, in an interactive session |

A changes what the person sees and nothing else. It also gives `Observation.Hook` its missing
source (the step 2c that was never built), so the desktop ring can name the tool. It grants
nothing: a forged post shows a false line in For you and approves nothing.

It does publish, and that is its one risk. A tool input is a shell command or a file's content, so
it can hold a token, and a project's streams are readable by every agent. So the post never holds
the input. It holds the output of `notify.DetailText` on it (`notify/scrub.go:39-46`): the whole
field replaced when `health.Redact` finds a secret's shape (`health/health.go:251`), then URLs,
paths and email addresses replaced, on one line, cut to 120 runes. `internal/scrub` is not that
control: it holds one file, `scrub_test.go`, a scan of the repository, and no runtime code. busmon
shows the line without its control and format runes. Its own `DetailText` already removes ESC,
BEL and U+202A to U+202E (`cmd/busmon/cells.go:54`, `removedControl` at `:32`); context-economy's
step 1 adds a rule that escapes them (its security finding S1; not on `99c5bc64`). The step's PR
names the one it uses and tests that one. A pattern redactor
is best effort: a secret of a shape it does not know passes.

| Guarantee | Depends on | Not covered, with its test |
|---|---|---|
| form A's post holds no raw tool input | every byte of the input passing through `notify.DetailText` before the write | a secret whose shape the redactor does not know, cut only by the 120 runes (stated, no test can cover it); a token shape posts `[redacted]` (test) |
| the line cannot move the person's screen | busmon removing or escaping control and format runes, as the step chooses | an input with ESC, BEL and U+202E reaches the screen with none of the three raw (test) |

B and C are a grant of authority: a tool call runs without a key pressed in the pane.

### 2.4 The grant's table (forms B and C)

Who matches: every role whose client has such a hook. In `roles.toml` at `99c5bc64` that is the
nine `claude-code` profiles and the one `codex` profile; `kimi-cli`, `grok` and `agy` are out
(§2.5).

| Input | Who can write it | Holds with `broker.acl` off | With it on | With the kernel fence's read wall (its Q5, PR 8) |
|---|---|---|---|---|
| the call (tool, input) the hook hashes | the client, from the model's call | n/a | n/a | n/a |
| the role name the post carries | the hook's env, which the agent's shell can set | no | no: bind it to the session the holder proves, as `rulesbind.go:19` does | same |
| the ask in `{p}:asks` | any agent (`bus/acl.go:44`) | no | no | no |
| the reply entry `human=yes typed=yes` | any agent on the shared `agent` user can add one with those fields | no | no | no |
| a person-only yes, `toolyes:<ask id>`, holding the call's hash | busmon and admin only (the `aclPersonOnly` pattern) | no: one user | yes, against the broker | yes |
| busmon's broker password file | the person; readable by every process of the uid (kernel-fence §3.2, spec lines 208-212) | n/a | an agent can read it and write as busmon | no |
| the launch's hook settings | the launch argv; a project `.claude/settings*.json` an agent could write is refused by the launch's config denies for Claude Code (`rolecfg/launch.go:592-598`) | best effort | best effort | yes, with the write fence |

Read back: the only record B or C may honour is the person-only yes, bound to the ask id and the
hash of the exact call, used once, with an expiry; never the reply entry, never `{p}:asks`. For
the later spec (security, on r1): the yes is also keyed by the session the holder proves, and is
consumed in the same script that reads it. A yes found by the call's hash alone could be spent by
a second agent that issues the identical call.

**Finding.** B and C can be built on the existing person-only proof. They are then exactly as
strong as the merge yes is today: sound against the broker where `broker.acl` is on, and open to
an agent that reads busmon's password file until the kernel fence walls reads. With `broker.acl`
off they would replace a key pressed in the pane, which only the person's terminal can send, with
a broker write any agent can make. That is weaker than today and must not ship in that state.

Sources this proof cannot see, for the review: a second hook file an agent adds in a folder the
client trusts; a client update that changes which hook wins (the page says a prompt tool and a hook
"race: whichever decides first applies"); the person answering in the pane while the ask is open
(the yes must then be void).

### 2.5 Per client

| Client | Hook that can approve | Ends the run and resumes | Source |
|---|---|---|---|
| Claude Code | `PermissionRequest` (interactive and `-p`); `PreToolUse` `defer` (`-p` only) | `defer`: yes, `-p` only. Form C: yes, interactive | hooks page (read) |
| Codex CLI | `PermissionRequest` allow or deny, 600 s default; `PreToolUse` deny or allow; no defer | not documented; what `codex exec` does on an approval nobody answers is not confirmed | <https://learn.chatgpt.com/docs/hooks> (read) |
| Kimi Code CLI | hooks can deny only; 30 s default timeout, fail-open | no | <https://www.kimi.com/code/docs/en/kimi-code-cli/customization/hooks.html> (read); hooks are not used here (`rolecfg/clients.go:28`) |
| Grok Build | `PreToolUse` allow or deny, 5 s default, fail-open; no `PermissionRequest` | no | <https://docs.grok.com/build/features/hooks> (read) |
| Antigravity (`agy`) | none found | no; headless "soft-denies" and exits 0 | <https://antigravity.google/docs/cli/headless> (read); hooks: not confirmed |

So "Claude Code first" is right, and Codex is the only second candidate.

### 2.6 If the person wants it built

1. Form A for Claude Code: the `PermissionRequest` hook, a display-only post that holds only
   `notify.DetailText`'s output for the input (§2.3), `Observation.Hook` fed from it. No grant.
2. Forms B or C behind a setting that refuses to turn on while `broker.acl` is off; the
   person-only `toolyes:*` kind; a spec of its own with the table above challenged by security.
3. C needs nothing from cleaning-up-agents §5: the agent stays in its pane, idle. Parking it while
   it waits is that spec's step 6.

## 3. Item 3: a local credential proxy (study, no build)

### 3.1 What an agent holds today

| Credential | How an agent reaches it | Where |
|---|---|---|
| its model login (a claude.ai or ChatGPT login in the client's own folder) | the client reads it; the launch removes only `ANTHROPIC_API_KEY` from the env | `rolecfg/launch.go:679-681` |
| the forge login (`gh`, `glab`) | stored by the CLI for the uid; `deliver` calls the CLI and passes the whole env. Every agent can run `git push` or `gh` itself: the delivery gate is "defence in depth, not a boundary" | `cmd/agentbus/deliver.go:85-91`, `:724-790`; decision 2026-11-02 forge delivery |
| any token in the launching shell's env (`GH_TOKEN`, `OPENAI_API_KEY`…) | inherited: the launch has no allowlist; `grep -n 'GH_TOKEN\|GITHUB_TOKEN\|OPENAI\|Setenv\|Environ' rolecfg/launch.go` at `99c5bc64` returns nothing | |
| the broker passwords | files of the uid; one shared `agent` user for every agent but master | `bus/password.go:23-47`; `bus/acl.go:27` |
| `~/.ssh`, `~/.config/gh` | readable; the deny rules apply to Claude Code only, are dropped for Codex, Kimi and Grok, and for `agy` only the Bash denies translate | `rolecfg/launch.go:603-610`; `rolecfg/agy.go:43-75`; kernel-fence §3.2 |

The last row decides the study: **a proxy only helps once the agent cannot read the credential
it injects.** On this host every agent runs as the person's uid, and the kernel fence (spec r4, not
built) fences writes, sockets and ports, not reads; its read wall is its question 5. A proxy
started today, beside a readable `~/.config/gh`, removes nothing. Its precondition is one of: the
credential owned by another uid (a system service), or the read wall.

### 3.2 Feasibility per credential and client

| Credential | Client | Injection by a proxy | Mark |
|---|---|---|---|
| Model, API key | Claude Code | yes: `ANTHROPIC_BASE_URL=http://localhost:<port>`, "your proxy receives plaintext HTTP requests, can inspect and modify them (including injecting credentials)" | <https://code.claude.com/docs/en/agent-sdk/secure-deployment> (read) |
| Model, subscription login | Claude Code | not on documented ground: through a gateway "a saved claude.ai login remains the active credential" and the gateway must forward it, so the client still holds it. Whether a proxy may inject a subscription token for a client that holds none is not documented | <https://code.claude.com/docs/en/llm-gateway> (read); the last point not confirmed |
| Model, API key | Codex CLI | yes: `model_providers.<id>` with `base_url`, or `auth` as a command that prints a bearer token | <https://learn.chatgpt.com/docs/config-file/config-reference> (read) |
| Model, ChatGPT login | Codex CLI | not stated in its docs | not confirmed |
| Model | Kimi, Grok, `agy` | not studied past their login commands | not confirmed |
| GitHub API (`gh`) | any (it is a tool, not the client) | yes: `gh` config `http_unix_socket`, "the path to a Unix socket through which to make an HTTP connection" | <https://cli.github.com/manual/gh_config> (read) |
| GitHub git over HTTPS | any | likely: `url.<base>.insteadOf` to a local plain-HTTP endpoint that adds the header and forwards over TLS; git has `http.extraHeader` and `http.proxy`, and no unix-socket option | git's `config/http.adoc` (read); the local endpoint itself not tested, to probe on a throwaway repository before any spec |
| Any HTTPS, by interception | Claude Code's sandboxed Bash only | built in, experimental: `sandbox.credentials` with `injectHosts` needs `sandbox.network.tlsTerminate`; Read, hooks and MCP servers run outside it | <https://code.claude.com/docs/en/settings-reference> (read) |

The agents here run on subscription logins (the quota rows `agentbus budget` prints are their
windows). So for the model credentials a proxy means moving to API keys, a cost decision that is
the person's and outside this note. That half is not recommended.

### 3.3 Where it is worth it: the forge

Anthropic's own hosted sessions do exactly this: "all GitHub operations go through a dedicated
proxy that keeps your real GitHub credentials outside the session's VM… the git client inside the
VM uses a scoped credential, which the proxy verifies and swaps"
(<https://code.claude.com/docs/en/cloud-environments>, read).

Here it would turn the delivery rule into a boundary. Today "only master and docs deliver, and
only a head both reviewers approved" is checked by `agentbus deliver`, which any agent can walk
around with `git push`. A forge proxy that holds the only credential can apply the same rule where
it cannot be skipped: a push is forwarded only for a ref whose head the verdict ledger approves,
from a caller the holder proves by ancestry (the proof `rulesbind.go:19` already uses), and reads
pass. A short-lived token handed to the agent (a GitHub App installation token "will expire after
1 hour", GitHub docs, read) is the simpler variant and the weaker one: the agent holds a
credential again, for an hour.

This is a spec of its own, after the kernel fence's read wall or with a second uid, and after the
git probe. It is not a step of this note.

### 3.4 One small thing that needs no proxy

The launch could pass an allowlist of env names instead of the whole env, with `env_refs` as the
existing way to name an exception (`rolecfg/launch.go:682-689`). It removes the tokens an agent
inherits by accident. It does not stop a read of a file. Asked as question 4.

## 4. Item 4: stable per-run context for prompt caching

### 4.1 What is already stable

The API caches a prefix in the order tools, system, messages, and "changes at each level
invalidate that level and all subsequent levels"
(<https://platform.claude.com/docs/en/build-with-claude/prompt-caching>, read). Claude Code "orders
each request so content that rarely changes between turns comes first": system prompt and tool
definitions, then project context (CLAUDE.md, auto memory), then the conversation
(<https://code.claude.com/docs/en/prompt-caching>, read). The article itself does not ask for
stable-first ordering; it says to keep the start of a run lean and to use prompt caching.

What the launch adds, read in `rolecfg/launch.go` at `99c5bc64`:

| Part | Where it lands | Varies between two launches of one role |
|---|---|---|
| the role prompt: "Role source" line, the role file, the skill paths, in that fixed order | appended to the system prompt (`--append-system-prompt`), `:197-228`, `:336` | only with the checkout and env it is launched from (absolute paths). No date, nonce, pane id, session id or model name |
| permissions and hooks | `--settings`, an insertion-ordered object, rules merged shared first then role, from slices | no. No Go map is iterated into argv or the prompt |
| the MCP config | `--mcp-config`, `encoding/json`, keys sorted | no |
| the first user message | `BootLine`, a constant, `:295` | no |
| the memory index | CLAUDE.md's import, so project context | when a note is added, for the sessions started after |
| the wake line | the conversation's tail; it carries a nonce and a count | yes, and that is harmless: nothing follows it |
| the model, for a profile set by tier | `--model`, resolved at launch time, `:556-562` | at a launch only, never inside a session |

So inside a session nothing of ours breaks the cache, and reordering the role prompt's three
parts would gain nothing: they are one block, constant for a role. **The directive's ordering is
already met for Claude Code.** For Codex and `agy` the role prompt is the first user turn
(`:347-366`, `:397-406`); their caching was not studied.

### 4.2 What is ours to do

**a. One launch flag, to probe before it is proposed.** The page says sequential sessions share a
prefix only when the startup git-status snapshot matches, and that
`--exclude-dynamic-system-prompt-sections` moves the per-user context out of the system prompt.
The flag exists on the installed client (`claude --help` on 2.1.347, 2026-12-14). Every pop is a
new session that pays the boot floor (62,572 to 66,591 tokens, context-economy §11.1, rank 1). If
the flag lets two sessions of this host share the tools and system prefix inside the cache's
lifetime, a pop's boot is read at the cache price instead of written. Whether it does is not
known: where the client puts its breakpoint relative to the appended role prompt is not
documented. The probe is one number: the cache write and cache read of a session's first request,
with and without the flag, two launches of one role a minute apart. `agentbus economy` should
print that pair per session start in any case (an addition to context-economy §5.3).

**b. The cache's lifetime, as a rule of §11 of context-economy, not a new mechanism.** The main
conversation's cache lives 1 hour on a subscription within plan usage, else 5 minutes (same page).
An agent woken after its cache has lapsed rewrites its whole standing context. That is the carry
of context-economy §2.1 seen from the other side, and it argues for what §11.2 and §11.3 already
propose (a cleared session before a long idle), never for keeping a cache warm with empty wakes.
Nothing to build here; the measure's per-wake write column shows it.

**c. Before a compaction.** Nothing makes an agent keep anything before `/compact`:
`grep -rn -i 'PreCompact\|pre-compact\|precompact' .` at `99c5bc64` returns nothing, and the
`dispatch.auto_compact` path types `/compact` with no step before it
(`dispatch/compact.go:175-194`). The context alert asks for a commit and a hand-off report
(`dispatch/contextalert.go:125`), which is the durable write when the agent obeys in time. The
article: "anything that needs to persist should be saved to memory along the way."

The client gives the place for it: a `PreCompact` hook, matchers `manual` and `auto`, whose
standard output on exit 0 becomes "instructions for the compaction summary" (hooks page, read).
Proposed: the launch adds a `PreCompact` hook that runs `agentbus roles compact-note`, which
prints, from the board and the bus and never from the session, the facts a summary must not lose:
the accepted requests' ids, the open gates' refs, the branch and head of the worktree, the last
drained id. This is the `owed:` line of context-economy §11.1 plus the cursor, built by the same
function, within the same 512 bytes. The hook never refuses the compaction (it never exits 2 and
never returns `block`): the page says blocking a compaction that a context-limit error triggered
fails the request. It does delay it, by its run time, which is at most 5 s (the table after this section).

The line is an instruction channel: what the hook prints sits above anything the session drains.
Its fields come from records other agents write. A gate's ref is not checked when a challenge is
sent (`bus.ValidRef`, `bus/swap.go:157`; `grep -rn 'ValidRef(' --include='*.go' .` minus tests at
`99c5bc64` gives one caller, `bus/swap.go:141`, the hand-off's gate check), and a branch name
is free text. So `compact-note` prints a field only when it passes its format, and drops it
otherwise, saying nothing of it: a task and an agent by `ValidName`, a ref by `ValidRef`
(`^[A-Za-z0-9._:-]{1,64}$`), a head of 40 hex characters, a cursor in a stream id's form, a branch
of the characters `[A-Za-z0-9._/-]`, at most 128. No field's text is ever printed as found.

Shared memory is not written at a compaction and cannot be: a note is a reviewed Git change
(`docs/memory/PROTOCOL.md`). What survives is the hand-off report on the bus and this line.

| Guarantee | Depends on | Not covered, with its test |
|---|---|---|
| no agent can put text into another's compaction instructions | every printed field passing its format; the line's fixed words are agentbus's own | a gate ref and a branch that carry a sentence and a newline are dropped, and the line holds no byte of them (test); a dropped field leaves the counts whole (test) |
| after a compaction the session still names what it owes | the client running the hook and using its output; Claude Code only | a client that ignores the output: the first brief drain after it prints the same `owed:` trailer (test on the trailer, context-economy step 9); the other four clients have no such hook (table of §2.5) |
| the hook cannot stop a compaction, and delays it by at most 5 s | the hook runs before the compaction and the client waits for it, so its run time is added, whatever it prints; it exits 0 always, and its `timeout` field is 5 s. A hook that reaches the timeout costs the full 5 s and gives the summary no instructions; the compaction then runs as it does today | the broker down or slow: the command gives up on its own after 2 s, prints nothing and exits 0 (test: a broker that never answers, the command returns within 3 s) |

**d. Folded into the prompt audit.** The harness audit ran `/doctor prompt-audit` on the role
files and skills (`docs/audits/harness-audit.md:45-69`); no finding of it concerns caching
(`grep -n -i cach` over the audit and `docs/audits/harness-audit/` gives only its token columns
and "plugin cache"). Two additions to that work, and no second pass:

1. A test, not an audit: `TestLaunchIsStable`. For each role and client, two builds of the launch
   on one commit and one env give the same prompt, settings and MCP argument, byte for byte, and
   none of them contains the date, a pane id, a session id or a nonce. It holds what §4.1 found by
   reading.
2. One line in the audit's note (`-- <note>`, audit line 65) for its next run (its P16, re-audit
   triggers): flag text in an auto-loaded file that changes without a decision behind it (a date,
   a count, a status), since CLAUDE.md and the index sit above every conversation.

### 4.3 Steps

| Step | Content | When |
|---|---|---|
| 4a | the probe of the flag: two launches, the first request's write and read; reported, no code | now |
| 4b | `TestLaunchIsStable` | any time; touches `rolecfg` tests only |
| 4c | the `PreCompact` hook and `roles compact-note` | with context-economy step 9, whose function it calls |
| 4d | the audit note's line | with the harness audit's next run |

## 5. Out of scope

- Headless (`-p`) agents, in any role.
- API keys in place of subscription logins.
- The collapse of superseded entries (context-economy §8.2, its question 5).
- The forge proxy's own design (§3.3): a later spec, after its two preconditions.
- Prompt caching in Codex, Kimi, Grok and `agy`.

## 6. Steps, in the order proposed

Context economy keeps the first place; nothing below moves one of its steps.

| Step | Content | Section | Waits for |
|---|---|---|---|
| 1 | the launch flag's probe | §4.2 a | nothing |
| 2 | `TestLaunchIsStable` | §4.2 d | nothing |
| 3 | `dispatch.wake_settle`, off by default | §1.5 | nothing; its default: the checkpoint |
| 4 | the `PreCompact` hook | §4.2 c | context-economy step 9 |
| 5 | form A of §2.3 (tell, no grant) | §2.6 | question 2 |
| later | forms B or C; the forge proxy | §2.6, §3.3 | questions 3 and 5, and a spec each |

Steps 1 to 3 touch disjoint files.

## 7. Questions for the person

1. **The wake window's default (§1).** A (recommended): 30 s, switched on at the context-economy
   checkpoint, from the measured count of §1.4. B: on now at 30 s. C: leave it off.
2. **Form A of the approvals (§2.3):** For you shows which tool a blocked pane is asking for; the
   answer is still given in the pane. A (recommended): build it for Claude Code. B: not now.
3. **Approvals answered from For you (forms B and C).** A (recommended): specify form C, usable
   only where `broker.acl` is on, and say in the spec what remains open until the kernel fence's
   read wall. B: wait for the read wall, then specify. C: drop it.
4. **The launch env (§3.4).** A (recommended): an allowlist of names, `env_refs` for the
   exceptions. B: leave the env whole.
5. **The forge proxy (§3.3).** A (recommended): a spec after the kernel fence's question 5 is
   answered, with the git probe first. B: a spec now, on a second uid. C: drop it.
