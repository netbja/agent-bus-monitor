- **The concierge role and its host project (concierge step 1b).**
  - **The role:** `roles.toml` gains `concierge`, a pop on Claude Code with Sonnet, then Codex read-only
    (`codex-review`). It has its own role file and the skill `skills/concierge/SKILL.md`: the person's
    language, sources, bounded reads, untrusted content, quotes only, and the answer and dialogue
    style. Its launch denies Edit, Write, delivery, merge, push and commit. It pops nothing.
  - **The host project:** a holder starts the `concierge` role only in the project `concierge`, and
    that project's holder starts nothing else: one per host, refused anywhere else before any
    launch. Nothing pops it yet; busmon's window (step 2) will.
  - **An ancestry that cannot be read:** the CLI and busmon used to connect as agent. They now keep
    the least rights the identity claims: a declared observer reads only, `AGENT_BUS_AGENT=concierge`
    gets the concierge user (a subset of agent's), and anyone else gets agent. The admin entry is still
    refused (security's note on 1a).
