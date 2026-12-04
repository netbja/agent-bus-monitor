- **An agent can ask for code-intel's install** (code-intel §10, step 3b). `agentbus code-intel
  install` run by an agent (its verified process ancestry, else `AGENT_BUS_AGENT` and
  `AGENT_BUS_PROJECT`) no longer stops at a refusal: it opens an ask in busmon, from that agent,
  "Install code-intel on <host>", naming each pinned binary (version, source, toolchain,
  SHA-256), the host and the directory, and exits 1 with nothing installed. Answer Install in
  busmon (For you) and the agent's next run installs exactly that: the question id binds the
  project, the host and a digest of the pins, platform and directory, so moved pins ask again.
  The yes counts only with busmon's proof (`{p}:installyes:<ask>`, the person's alone under the
  broker ACL, written with the answer): an agent answering its own ask installs nothing. With the
  broker ACL off no yes can be proven, so an agent is refused and the person runs the command in
  their own shell, as before. A No stands until the pins change. The person's own run at a
  terminal is unchanged.
