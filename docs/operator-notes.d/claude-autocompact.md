- **`options.autocompact`: Claude Code's auto-compact window, per profile** (claude-autocompact). Claude
  Code v2.1.334 compacts a 1M model near 400K tokens by default. A `claude-code` profile's `autocompact`
  (`"auto"`, or 100000 tokens and more as digits, `k` or `m`) becomes `CLAUDE_CODE_AUTO_COMPACT_WINDOW`
  in tokens, set by the launcher after `env_refs` and the shell (`rolecfg/autocompact.go`), so the profile
  outranks the person's settings and a saved `/autocompact`; `"auto"` deletes an inherited one; absent,
  nothing is touched. Env, not `--autocompact`: no flag joins the launch's required `--help` flags, and
  an older claude ignores the variable. Refused with `env_refs` for the same variable, and by every other
  client's option check. **Don't put it in the repository's `roles.toml` in the release that adds it**:
  the previous release's update fails on an unknown Claude option. **Open:** whether the statusLine's
  `context_window.used_percentage` counts against the model's context or the window; against the
  context, a 400K window compacts near 37 % and `dispatch.context_alert`/`context_urgent`/`auto_compact`
  never fire.
