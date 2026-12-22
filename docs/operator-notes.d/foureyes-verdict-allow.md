- **foureyes records its own verdicts without Claude Code's auto mode check** (foureyes-verdict-allow, the person's
  answer to ask 1797949381322-0). Auto mode refused some of them as `[Self-Approval]`. `[roles.foureyes.tool_rules]`
  now allows `agentbus verdict --as foureyes …`, and the launch adds the `--project <p>` spelling for its own project;
  `roles/foureyes.md` gives that form. The CLI refuses an `--as` that is not `AGENT_BUS_AGENT`, not first, or given
  twice. Deliver stays denied; merge, `gate close` and another agent's verdict have no allow, so auto mode still decides
  them. What it costs: no classifier reads a foureyes verdict any more, one on a change of a role's own text included.
  Probed on Claude Code 2.1.355: a chain, `$( )`, backquotes, `<( )`, an output redirect and an input file from outside
  the working directory fall out of the allow. A plain `$NAME` does not: its value lands in the verdict's text, as it
  already did for `agentbus status foureyes …`. It takes effect at foureyes' next launch.
