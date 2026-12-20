- **A Claude Code launch writes every `Bash(...)` deny and ask again in each form rtk runs a command in
  (tools-t0).** rtk's hook rewrites a command to `rtk <command>` before Claude Code matches its rules,
  and `rtk` is not a wrapper the client strips; its runners `rtk bypass`, `rtk proxy`, `rtk run`,
  `rtk err`, `rtk summary` and `rtk test` run the command after them unchanged. So `Bash(git push * dev)`
  alone no longer matched the push that runs, and an ask such as infra's `ansible-playbook` stopped
  asking. The launch adds `rtk <pattern>` and `rtk <runner> <pattern>` for each, derived from the lists
  (`rolecfg/rtkdeny.go`), never committed, and never an allow. A list holding any `Bash` rule also takes
  the forms that run any command whatever its words: `rtk -*`, `rtk rtk *`, and `rtk <runner> -*`,
  `rtk <runner> rtk *` for each runner, so `rtk run -c "…"` or `rtk bypass rtk git push …` is denied
  (or asked) whole; `rtk bypass <command>` stays outside them. Not covered: a command after a variable
  assignment (`rtk run X=1 git push`) or a wrapper (`rtk bypass timeout 5 git push`, `nice`, `nohup`,
  `env`, `command`), a rename (`cat` → `rtk read`), another rewriting hook, `sh -c`, a
  path to git. grok, agy, Codex and kimi launches are unchanged. The forge's branch protection stops only a
  force-push or a deletion of `dev`/`main`, so for a plain push these launch denies are the barrier.
