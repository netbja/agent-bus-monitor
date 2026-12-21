- **busmon's round-3 acceptance tests (`tests/acceptance/busmon`) run only for a PR that has landed
  or is asked for.** Each test runs busmon's built binary in a pty on the disposable test broker. It
  runs when `cmd/busmon/testdata/acceptance-landed` lists its PR (`pr2` … `pr11`, one per line;
  each coder PR adds its own line) or when `AGENTBUS_ACCEPTANCE` names it (`pr3,pr4` or `all`),
  and skips otherwise; a PR so named fails without a test broker rather than skip. A step's check:
  `AGENTBUS_ACCEPTANCE=prN agentbus run --cap --test-broker -- go test ./tests/acceptance/busmon -count=1 -timeout 20m`.
  `tests/acceptance/**` is a guardrail path: a coder never edits it; a wrong test goes back to
  the architect.
