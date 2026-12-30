- **busmon's quick light or dark switch** (ui-theme-toggle): `☾` (dark on screen) or `☼` (light), left of
  the clock on the first line. A click, also over the open chat, or `/theme` (`/` or Ctrl+P) shows the
  other theme at once and writes `display.theme` in `config.toml`. No letter key: `/theme` is the
  keyboard's way, and the one left when a narrow header has no room for the icon.
  - With `display.icons = "nerd"` the icon is the Nerd Font's full moon or sun (`nf-md-moon_waning_crescent`,
    `nf-md-white_balance_sunny`) and a blank cell, both cells clickable; `off` and `agent-font` keep `☾` and `☼`.
  - It writes `dark` or `light`, so it ends `auto`: `C` sets `auto` again.
  - Under `--theme` or `AGENT_BUS_BUSMON_THEME` the screen still switches, but nothing is written: the
    message line names which of the two decides at the next start (a project switch, `/project`, is one).
  - A write that fails leaves the new theme on screen and says it is not saved. On a stopped project
    opened read-only, the switch is refused, as every setting.
  - With NO_COLOR or without true colour the two themes share their colours: the choice is saved, only the
    icon turns, and the message line says so.
