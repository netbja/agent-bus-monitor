- **`agentbus projects` groups projects by state** (`cmd/agentbus/projects.go` gathers,
  `projects_text.go` draws): NEEDS ATTENTION (partly up: something runs and something that should does
  not), RUNNING, UNKNOWN, STOPPED, NOT STARTED (a template the broker has never heard of), LEFTOVERS (no
  template, nothing running); an empty group is not shown. Only NEEDS ATTENTION names what is down and
  the command for it: `agentbus up <p>`, `agentbus -p <p> resume` for a suspended project (a suspend
  stops the services and leaves the agents), `agentbus -p <p> service start` without a template. AGENTS is
  alive/total of the template's agents, plus `n?` for those nothing is known of: never counted dead, no
  more than a parked agent, which left on purpose (3/4 under RUNNING). UNKNOWN exists because the broker
  or the service manager can be unreadable: it is said once at the top, and a project it leaves in doubt
  is not called stopped; so is one whose template is there but does not parse. LAST ACTIVE is `busmon
  --list`'s time. On a narrow terminal the directory is shortened from its start, then dropped, then LAST
  ACTIVE; a pipe gets everything, without colour. `--json` keeps every field and value (its `dead` still
  counts a parked agent) and gains `state`: `attention`, `running`, `unknown`, `stopped`, `not_started`,
  `leftover`. It suggests no command that starts every project at once.
