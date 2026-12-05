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
  - Ten sounds are embedded, each with its author and licence in `internal/sound/sounds/CREDITS`:
    six from Kenney's Interface Sounds (CC0), and four from the freedesktop sound theme 0.8
    (alert: Damien Sandras, GPLv2+; done: Ivica Bukvic, CC-BY-SA; soft: Lucas McCallister,
    CC-BY-SA; done2: the Pidgin developers, GPLv2). The repository is MIT; those four keep their
    own licence, and their notice ships with them. The defaults are the unnumbered files
    (request, alert, soft, done).
  - Only decision and prompt sound for now, and only they have settings (`sound.events` takes
    those two, `sound.file.decision` and `sound.file.prompt`). blocked, stall, fail, for-you, done
    and merged get theirs when busmon raises them.
