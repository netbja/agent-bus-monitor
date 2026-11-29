- **`up` says whether linger is on; the holder's terminal lines carry `AGENT` and `PROJECT` (resource-limits
  step 4d-3).** Under systemd, `agentbus up` prints `linger: enabled` or `linger: disabled`; with `--yes` it runs
  `loginctl enable-linger $USER` itself (`linger: enabled (by --yes)`), and a refusal (polkit) is printed and fails
  nothing. Linger is never disabled. The holder's lines about one terminal (cap B, scopes, a latched screen) go to
  journald through its native socket with `AGENT=<role>` and `PROJECT=<p>`, so
  `journalctl --user AGENT=coder PROJECT=<p>` finds them; without the socket they go to stderr. A holder killed
  outright ends every agent it held (each is reported lost), as before.
