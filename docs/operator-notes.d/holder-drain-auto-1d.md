- **Claude Code launches refuse turns from outside the terminal (holder-drain-auto 1D).** Every
  Claude Code launch's `--settings` now carries `"disableRemoteControl": true` and
  `"crossSessionInbound": "refuse"`, and its environment `CLAUDE_CODE_DISABLE_CRON=1` (set last,
  over any inherited value). So an agent takes no Remote Control session from claude.ai or the
  phone app, no cross-session message, and no session cron: `/loop` and scheduled tasks are off
  in agents. The launch also passes none of `--channels`, `--input-format`, `--sdk-url`. This is
  defence in depth for the drain's idle proof, which never rests on it (managed settings outrank
  `--settings`). It takes effect at each agent's next launch.
