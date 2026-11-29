- **The onboarding's answers (onboarding step d3).** `agentbus init keep <reply id>...` (the architect's) copies the
  person's typed replies to onboarding asks (task `onboarding`, as the ask's kept record holds them) into
  `{p}:onboarding:answers`, a record a backup keeps, so the words outlive the cmd stream; it reads a rolled-out reply from
  the history archive, and one refused id keeps none. Each kept line prints its `hmac-sha256:` MAC, and `agentbus init
  mac <reply id>` prints one alone, for `state.json`. The key is 32 random bytes in
  `<user cache dir>/agentbus/onboarding-<project>.key` (0600, in a 0700 directory), made once on first need and never
  printed; a key that is a link, not a regular file, readable by others or not 32 bytes is refused, never replaced.
  `agentbus init forget-answers` deletes the kept answers, and `agentbus init --export-answers [<path>]` writes them as
  Markdown (default `.agent-bus/onboarding-answers.md`) only where `git check-ignore` says the path and its
  temporary file beside it (`.answers-export-*`) are ignored (a tracked file never is), through a fresh file renamed into
  place, never through a link or into an existing file; both are the person's, refused from an agent.
