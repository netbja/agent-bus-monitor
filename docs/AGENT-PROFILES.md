# Agent execution profiles

`agent-launch <role> <project>` supports Claude Code, Codex and **Kimi CLI**; Claude Code also
supports resuming a session through the launcher.
Roles and skills describe the work. A profile selects the client, provider, model
and optional native permissions. Boot and `agent-spawn` use the same launcher.
The existing unversioned `roles.toml` keeps its Claude behavior; no migration or
live session restart happens automatically.

## Select a project configuration

Copy [the mixed-team example](../examples/roles.mixed.toml), replace its model
placeholders with IDs/aliases configured on your accounts, and set `ROLES_TOML`
to its absolute path. The scripts resolve it with `agentbus roles` (build it first: `./setup.sh install`).

```sh
ROLES_TOML=/path/to/project/roles.toml AGENT_LAUNCH_DRYRUN=1 scripts/agent-launch coder demo
ROLES_TOML=/path/to/project/roles.toml scripts/link-role-skills.sh
ROLES_TOML=/path/to/project/roles.toml scripts/agent-launch coder demo
ROLES_TOML=/path/to/project/roles.toml scripts/agent-launch coder demo --resume <session-id>
```

The dry-run validates the manifest, role prompt and required skill files; it does
not contact a provider, launch a client, write cache files or publish on the bus.
It shows the requested configuration, not a measurement of the model actually
served. At execution, the launcher checks the client's required flags via `--help`.
Authentication and model availability remain the native client's responsibility.
Resume only Claude Code sessions with `agent-launch <role> <project> --resume <session-id>`; this
keeps the role's settings and launcher environment. Do not run `claude --resume` by hand. Other
clients are rejected for resume until their native flags are explicitly supported.

For a homogeneous team, omit each role's `profile` override: every role uses
`defaults.profile`. For a mixed team, select a complete profile per role. Profiles
are not merged: a Codex role cannot inherit Claude permissions or a fallback.
In schema v2, role fields are `profile`, `tier` and `skills`; move legacy `model`,
`permission` and `fallback` into the appropriate profiles. Unknown fields fail.

Bootstrap persists the selected manifest path into generated workspace tabs.
Existing workspace templates require regeneration with `bootstrap new` to change
that selection; recall does not rewrite them. Spawn carries the same manifest into
its new tab and uses the caller's working directory as the project directory.
Do not remove/move a referenced manifest while its workspace template uses it.

## Effort is optional; the shipped Opus profiles pin `medium`

**Leave `reasoning` absent to keep the client's/provider's normal setting.** The
shipped `roles.toml` sets it on its three Opus profiles (`claude-opus`,
`claude-opus-fallback`, `claude-opus-manual`): `reasoning = "medium"`, passed as
`--effort medium`. Without it, a level saved in one pane (`/effort`, the model
picker) is every Opus role's at its next launch. `--effort` wins over that saved
level; a level picked in the running session and `CLAUDE_CODE_EFFORT_LEVEL` still
win over `--effort`. `codex-review-frontier` (`reviewer-codex`) sets `reasoning = "high"`:
Codex's own default for its model is `low`. No other shipped profile sets one. A
profile opts in with:

```toml
[profiles.review]
client = "codex"
provider = "openai"
model = "your-compatible-model"
# Optional only; declare the levels verified for this model/provider:
reasoning_levels = ["low", "medium", "high", "xhigh"]
reasoning = "xhigh"
```

`reasoning_levels` is an operator declaration of model support, not an automatic
provider probe. The adapter also checks its own supported values. `standard` is
not translated silently to `medium` or to the absence of a setting. Omit reasoning
to use defaults. There is no cross-provider fallback.

## Native client differences

| Client | Model/provider selection | Role instructions | Explicit effort override |
| --- | --- | --- | --- |
| `claude-code` | `--model`; provider routing remains native environment/auth configuration | Appended system prompt | `--effort`, only supported declared levels |
| `codex` | `--model` and `model_provider` configuration | Additive initial role prompt, preserving existing developer instructions | `model_reasoning_effort`, only supported declared levels |
| `kimi-cli` | `--model` selects an already configured native model alias and its provider | Generated `--agent-file` Markdown wrapping the base prompt | No verified override in the tested CLI; leave absent |
| `grok` | `--model` (ids from `grok models`, provider `xai`) | `--rules`, appended to Grok Build's system prompt | `--reasoning-effort` exists but its `--help` lists no levels; leave absent |
| `agy` | `--model` (an id as `agy models` prints it, provider `google`) | `-i`, the initial user turn (agy reads `AGENTS.md` itself) | `--effort`: `low`, `medium`, `high`, `xhigh`, `max` |

For Codex, `provider` is the native provider ID already configured in Codex. For
Claude and Kimi, it labels the selected native configuration; changing this label
alone does not change an endpoint or account. **Kimi CLI is a client; using a Kimi
model through a different client is a separate configuration.**

Optional native permissions live in `profiles.<name>.options`:

- Claude: `permission` is **required**, one of `acceptEdits`, `auto`, `bypassPermissions`,
  `manual`, `dontAsk`, `plan`, passed as `--permission-mode`; optional `fallback` model. A Claude
  profile without one, or with `default`, is refused when the manifest loads: claude has no
  `default` mode to pass, so it would fall back to `permissions.defaultMode` in the user's
  `~/.claude/settings.json`, which would then decide silently (it can be `auto`). `manual` asks
  for everything. A schema 1 role names it on the role.
- Claude: optional `autocompact`, Claude Code's auto-compact window. Since Claude Code v2.1.334 a
  model with a native 1M context compacts near 400K tokens by default (`auto`). A size of at least
  100000 tokens (`"400k"`, `"1m"`, or digits) sets `CLAUDE_CODE_AUTO_COMPACT_WINDOW` in tokens for the
  launch, which outranks every other source Claude Code reads (settings, managed settings,
  `--autocompact`, a saved `/autocompact`). `"auto"` removes an inherited variable so Claude Code's own
  window applies. Absent, agent-bus sets nothing. The option and `env_refs` for that variable together
  are refused. Claude Code only: any other client's options refuse it. The dispatcher's
  context thresholds (`dispatch.context_alert`, `context_urgent`) are percentages of the context
  Claude Code reports, so a window well under that context can compact before they fire.
- Claude: optional `sandbox` (`true` or `false`, claude-bp §7). `true` adds to the launch's
  `--settings` `"sandbox": {"enabled": true, "failIfUnavailable": true, "allowUnsandboxedCommands":
  false, "autoAllowBashIfSandboxed": false}`: Bash runs in Claude Code's sandbox, a host where it cannot start fails the launch instead of
  running unsandboxed, and no command may ask to run outside it. Nothing is excluded and Bash is not
  auto-allowed, so the permission rules and the classifier still judge each command. Absent or
  `false`, no sandbox key is written. `agentbus doctor permissions` proposes it per profile; nothing
  sets it for you.
- Codex: `sandbox` (default `read-only`), `approval` (default `on-request`), `reviewer` (`user`
  or `auto_review`; absent, Codex's own default), passed as `-c approvals_reviewer=`: who answers
  an approval request. `auto_review` is what `--approve-for-me` sets, without that flag's
  `workspace-write` sandbox; an escalation it approves runs outside the sandbox. Every Codex
  launch also sets `tui.status_line` to the model, the context used and the tokens used, which
  Codex's footer does not show by default. `reviewer_rules` (`on`/`off`, default off;
  codex-auto-approve): a role that may run on such a profile is a *rules role*: its `status`,
  `report` and `verdict` (`verdict --as <you>`) run only from its own session, proven by the
  holder before the bus, else refused; each passed call is logged to
  `<state>/codex-rules/<project>.log`. The repository's `roles.toml` turns it on one release
  after the release that adds it (the previous release's update must still parse it).
- Kimi: `permission` (`default`, `yolo`, `auto`, `plan`); default omits the flag.
- Grok: `permission` (`default`, `acceptEdits`, `auto`, `dontAsk`, `bypassPermissions`, `plan`,
  passed as `--permission-mode`, **always**, `default` included: grok otherwise takes the mode of
  the user's `~/.grok/config.toml`, where `permission_mode = "always-approve"` is common and would
  silently replace the profile's `default`. `--sandbox` and `--always-approve` are
  not exposed, and `tool_rules` are not applied (Claude Code only). Resume is refused, as for the
  other non-Claude clients.
- agy: `permission` (`default`, `accept-edits`, `auto`, `plan`, `skip`) and `sandbox` (`true` or
  `false`, a boolean). `default` passes no mode, so agy asks before each tool use;
  `accept-edits`, `auto` and `plan` pass `--mode`; `skip` passes `--dangerously-skip-permissions`;
  `sandbox = true` passes `--sandbox`. Whatever the profile, the launcher passes `--settings` with
  a session file in its cache (agy never saves it): `toolPermission = request-review` (it beats an
  `always-proceed` in your own agy settings), `allowNonWorkspaceAccess = false`, and
  `permissions.allow = []`, which replaces your own agy allows for the role. A `Bash(<prefix>)`,
  `Bash(<prefix>*)` or `Bash(<prefix> *)` deny becomes `command(<prefix>)`; any other rule (a
  `Read`/`Edit` rule, a `*` inside the pattern) has no agy form and is named at launch
  (`agy: N tool rules have no agy form and are not enforced: …`). `skip` and `auto` are named as
  elevated, `skip` without the sandbox too. `agentbus roles doctor` shows both on a `risk:` line
  under the agent (`"risk"` in `--json`), in the same words; it never changes the verdict. No turn hooks (agy takes none per session) and no
  resume. In a role's pane prefer approval 1 or 2: 3 persists the allow to your own agy settings.

These names are not portable equivalents. No generic permission bypass is added.
Review-only instructions are not an operating-system sandbox: native permissions
still determine what a client can execute. Configure shell/network permissions
needed for bus reports independently of permission to modify the audited code.

The launcher removes `ANTHROPIC_API_KEY` for every client (it would bill pay-as-you-go,
and a role prompt could tell the model to read it) unless `AGENT_LAUNCH_KEEP_API_KEY=1`,
or the profile names it as an `env_refs` target. Native base URL/token variables remain
available. `env_refs` cannot set the dynamic-linker, shell, interpreter or git hook
variables (`LD_*`, `DYLD_*`, `BASH_ENV`, `NODE_OPTIONS`, `GIT_SSH_COMMAND`, `GIT_CONFIG*`, `PYTHON*`, editors and pagers, …)
nor `HERDR_*`. A profile with elevated options (`bypassPermissions`, `dontAsk`, `danger-full-access`,
`approval = "never"`, `reviewer = "auto_review"`, Kimi's `yolo` and `auto`) is announced on stderr before the client starts. Optional profile
`env_refs` maps target environment variable names to existing source variable names
without storing their values in the manifest:

```toml
[profiles.claude.env_refs]
ANTHROPIC_BASE_URL = "TEAM_ANTHROPIC_ENDPOINT"
ANTHROPIC_AUTH_TOKEN = "TEAM_ANTHROPIC_TOKEN"
```

Never put credentials in models, options or prompts. Dry-run does not print
resolved environment values. Process-control and bus identity overrides through
`env_refs` are rejected. Existing user authentication settings are not rewritten.

## Skills and cached launch files

The installer resolves all requested skills and checks collisions before writing
links. Claude uses `~/.claude/skills`; Codex and Kimi use `~/.agents/skills`.
`SKILLS_DEST` overrides the destination for isolated installs. A real file or
folder at a target is preserved and causes an error. Sources remain the repository
and the collection selected by `POCOCK_SKILLS_ROOT`.

Schema v2 also includes required skill source paths in the role prompt, so the
agent can read them directly if native invocation is unavailable. Relative links
must be resolved against each source document's directory. The installer does
not guarantee an agent followed instructions; review the first actual session.

Kimi agent definitions and custom-adapter launch specs are private cached files
under `${XDG_CACHE_HOME:-~/.cache}/agentbus/launch`, overridable with
`AGENT_LAUNCH_CACHE`. Files are content-addressed and retained for session reuse;
remove obsolete files only when those sessions no longer need them. They contain
role instructions/configuration, so keep credentials out of these inputs.

The launcher exports `AGENT_BUS_CLIENT`, `AGENT_BUS_PROVIDER`, `AGENT_BUS_MODEL`,
`AGENT_BUS_PROFILE` and `AGENT_BUS_REASONING` as requested configuration. It clears
an inherited `CLAUDE_CODE_SESSION_ID` so a child cannot report its parent's usage.
The existing collectors cover Claude sources only. Other usage is unavailable,
not zero; retained usage rows are historical observations with their own timestamp.
No new provider quota collector or TUI telemetry is implied by this change.

## Additional clients/providers

Register an executable adapter in a trusted local manifest:

```toml
[adapters.my-client]
executable = "./adapters/my-client"

[profiles.other]
client = "my-client"
provider = "my-provider"
model = "my-model"
```

An adapter may also say how to list its models (model-detection §3.9), so
`agentbus models` and `models check` (which refreshes the table first when it is
24 h old) read its catalogue next to the built-in clients'. The `model-catalogue`
health check and the daily refresh run in the dispatcher and read the built-in
clients only (`dispatcherModelReaders`):

```toml
[adapters.my-client]
executable = "./adapters/my-client"
models = ["./adapters/my-client", "models"]   # a fixed argv, run without a shell
```

The command prints one `id<TAB>label` line per model (the format of `agy models`);
other lines are ignored. Its executable is relative to the manifest, like
`executable`. The rows go under the provider its profiles name: one provider per
adapter, and never a provider a built-in client already reads (anthropic,
openai, xai, moonshot, google). Its answer is live, so its source age is the read's.
Only `agentbus models` (run by a person or an agent) runs this command; the
dispatcher never does, since it never runs repository code. Its rows age until
the next `agentbus models`, and the `model-catalogue` health check says
`agentbus models --refresh` when they are too old.

The executable path is relative to the manifest. The launcher calls it directly,
without a shell, with `--spec-file <path>`. The JSON contains `client`, `provider`,
`model`, `role`, `project`, `profile`, `prompt`, `prompt_path`, `skills`, `options`,
`manifest` and optional `reasoning`/`reasoning_levels`/`env_refs`. The inherited
bus identity and resolved environment are already set. The adapter must validate
native options/capabilities, preserve default effort when absent, load the prompt
and skills, and propagate the client's exit status. It must not log secrets.
The dry-run does not execute extension code. This is trusted local executable
configuration, not a mechanism for executing adapter commands received on the bus.

## Security reviewer

`agent-spawn security "$AGENT_BUS_PROJECT"` starts the on-demand reviewer.
The [role](../roles/security.md) and [skill](../skills/agent-bus-security/SKILL.md)
cover repository vulnerabilities, evidence, severity/confidence and proposed
corrections. Foureyes retains functional correctness and regression review.
Findings with the same root cause reference the existing task; master assigns
corrections. Security does not apply patches or introduce an automatic merge veto.

## Verification and sources

Local help/version inspected on 2026-09-27: Claude Code 2.1.283, Codex 0.157.1,
Kimi CLI 0.41.0. This is a verified CLI surface, not a claimed minimum-version
matrix or a successful authenticated model call. Older Kimi distributions with
YAML agent definitions are not covered by the Markdown adapter.

Official references:

- [Codex configuration](https://learn.chatgpt.com/docs/config-file/config-reference)
  for provider selection and effort; [skills](https://learn.chatgpt.com/docs/build-skills)
  for skill discovery.
- [Kimi agent definitions](https://moonshotai.github.io/kimi-code/en/customization/agents.html)
  for Markdown agent files and base-prompt inclusion;
  [Kimi skills](https://moonshotai.github.io/kimi-code/en/customization/skills.html).

Automated tests use fake clients and isolated paths. They check actual argument
boundaries, role instructions, environment, error propagation, effort defaults,
profile isolation, extension specs and installer preflight. No authenticated
inference or live-bus interaction is part of these tests.
