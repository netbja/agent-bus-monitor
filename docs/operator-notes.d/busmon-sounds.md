- **busmon plays a sound per event (busmon-sounds).** A new decision for you or a pane blocked on
  its client's prompt plays an embedded sound through this machine's player (paplay, pw-play,
  ffplay, mpg123 or mpv; afplay on macOS, PowerShell on Windows), at most one every 3 s. The
  terminal bell plays instead over SSH (`SSH_CONNECTION`), with no player, or with
  `sound.mode = "bell"`.
  - Settings (config.toml or Shift+C, Attention): `sound.mode` (player, bell, off),
    `sound.volume` (0-100, 70), `sound.events`, `sound.quiet` (empty: `notify.quiet`'s) and
    `sound.file.<event>`. On a sound row, ←→ picks an embedded sound or none and `p` plays it; a
    .wav, .ogg or .mp3 of your own is written in config.toml (relative to its folder).
    `AGENT_BUS_SOUND=off` mutes busmon whatever the file says. With `sound.mode` unset, the old
    `waiting.bell = false` still means silent.
  - The embedded sounds are CC0 only (Kenney's Interface Sounds), each named with its original in
    `internal/sound/sounds/CREDITS`. No `done` sound is embedded yet, so done and merged are silent
    until one is picked.
  - Only decision and prompt sound for now. blocked, stall, fail, for-you, done and merged have
    their settings but nothing in busmon triggers them yet.
