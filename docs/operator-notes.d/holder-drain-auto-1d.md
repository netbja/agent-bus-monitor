- **Claude Code launches refuse turns from outside the terminal (holder-drain-auto 1D).** Every
  Claude Code launch's `--settings` now carries `"disableRemoteControl": true` and
  `"crossSessionInbound": "refuse"`, so an agent takes no Remote Control session and no
  cross-session message, and the launch passes none of `--channels`, `--input-format`,
  `--sdk-url`. This is defence in depth for the drain's idle proof, which never rests on it:
  managed settings outrank `--settings`. It takes effect at each agent's next launch.
