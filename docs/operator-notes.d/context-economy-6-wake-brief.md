- **The wake line names the brief drain (context-economy §8.1).** The dispatcher now types
  `Run: agentbus --project <p> subscribe --drain --brief <agent>`: one line per entry, its body cut at
  `bus.read_clip` bytes (600 by default), on a character, then escaped, and ended
  `… (+N bytes: agentbus show <id>)`; a person's entry prints whole. `--drain` without `--brief` still
  prints JSON, every entry whole. Roles with an exact drain rule (security; the launch's `--project`
  spelling) allow both forms this release; the JSON form's rule goes in the next one.
