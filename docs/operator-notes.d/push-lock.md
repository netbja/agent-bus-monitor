- **A role that does not deliver cannot `git push` to the project's repository: git itself refuses (push-lock).**
  At each launch the launcher adds `url.<target>.pushInsteadOf` rules to the client's `GIT_CONFIG_COUNT`,
  `GIT_CONFIG_KEY_n` and `GIT_CONFIG_VALUE_n`, for each remote of the launch folder and the usual spellings of its
  repository, so `git -C`, `sh -c`, a full path or an alias is refused too, feature branches included:
  `'/dev/null/agentbus-push-lock/this-role-does-not-push/ask-master-to-deliver' does not appear to be a git repository`.
  Fetch, pull, commit and worktrees work as before. master, docs and your own terminal push as before; a push you
  type inside a locked agent's client (`! git push`) is refused. Claude Code, codex, grok and agy are locked;
  kimi-cli and other adapters are not. No role with `delivers = true` in `roles.toml`: nobody is locked.
  A remote that could not be locked gives one line at launch: `note: a push to <remote> is not locked for <role>: …`.
  **To turn it off**, for this machine, in `config.toml` (yours alone; an agent's next launch applies it):
  ```toml
  [delivery]
  push_lock = "off"
  ```
  or for one project under `[project.<name>.delivery]`, whose word wins. The denies by text (guardrail-push-deny) stay.
  **It stops an agent that forgets, not one that means to: it is no security boundary**, the forge's branch rules are.
  Not covered: unset variables (`env -i`); an address with user info, a port, other capitals, an ssh host alias, no `.git`,
  or through a symbolic link; a remote added or changed since the launch; a remote whose address may hold a secret (any
  `?`, a user name other than `git` over ssh, a `<helper>::` address) or that only your own git config names: both
  reported at launch. A token written in an address's path looks like a repository's name: it is copied to the
  client's environment and, for codex, its arguments, which every user of the machine can read. Also not covered: codex with `GIT_CONFIG_*` entries of your own and a
  policy that drops them; a write through the forge's API (`gh api`, `gh pr merge`); an observer's session; a tool that
  sets its own `GIT_CONFIG_COUNT`.
