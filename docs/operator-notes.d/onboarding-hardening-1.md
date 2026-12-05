- **Startup choices saved without starting (onboarding-hardening step 1).** `agentbus start <project>
  --folder <dir> --auto on|off [--roles ...] --save` writes the project's template and nothing else:
  no `up`, no `start.team`, no name recorded, no console. busmon's start panel (step 2) runs it, then
  `agentbus up`.
  - A team may now name a pop role (it launches as a template tab; its tier is unchanged). A role
    with `approval = "person"` (deploy, infra) is refused. Each profile is checked through
    `MayRunOn` (own, fallbacks, `alt_profiles`).
  - The answer is the template's `[start] auto`. With `auto = false`, every launch of the project
    lowers each builtin client to its ask-before-acting mode: Claude and grok `default`, Codex
    `workspace-write`, `on-request` and no `auto_review`, kimi and agy without a mode flag. Absent
    means today's launch. Every template rewrite keeps `[start]`, as it keeps `[delivery] base`.
  - `start --yes` and `--save` refuse an agent caller (`AGENT_BUS_AGENT`, or a registered agent
    among the ancestors). Where the broker cannot be read to check, they refuse too: run
    `agentbus start` without `--yes` in your own terminal.
