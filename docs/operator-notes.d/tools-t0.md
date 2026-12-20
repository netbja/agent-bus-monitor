- **A Claude Code launch denies every `Bash(...)` deny twice: as written and with the `rtk ` prefix
  (tools-t0).** rtk's hook rewrites a command to `rtk <command>` before Claude Code matches its rules,
  and `rtk` is not a wrapper the client strips, so `Bash(git push * dev)` alone no longer matches the
  push that runs. The doubles are derived from the deny list at launch (`rolecfg/rtkdeny.go`), never
  committed, never an allow (`rtk err`, `rtk test` run any command). They hold only while rtk rewrites
  by prefixing; a rename (`cat` → `rtk read`), another rewriting hook, `sh -c` or a path to git escape
  them. grok, agy, Codex and kimi launches are unchanged. The forge's branch protection stops only a
  force-push or a deletion of `dev`/`main`, so for a plain push these launch denies are the barrier.
