- **Key names are case-insensitive (settings-key-capture (1)).** `attach.prefix` takes `F12` as `f12`, and
  `Ctrl+G` as `ctrl+g`: in busmon's Settings (Shift+C), in `config.toml`, in `AGENT_BUS_ATTACH_PREFIX`, in
  `agentbus attach --prefix` and in the client profiles' `[keys]` tables. The lowercase form is the one stored,
  whoever writes it. A reserved key (ctrl+c/d/h/i/j/m/q/s/z) is refused in any case.
