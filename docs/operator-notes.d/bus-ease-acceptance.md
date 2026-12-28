- **The acceptance tests of bus-ease `be4` to `be8` are in `tests/acceptance/cli`** (`be4_test.go` to `be8_test.go`,
  the helpers and what must not change in `busease_test.go`). A step's tests run when `cli/testdata/acceptance-landed`
  lists it (`cliBe4` to `cliBe8`; the PR that builds the step adds its line) or when `AGENTBUS_ACCEPTANCE` names it, and
  skip otherwise. A step's check:
  `AGENTBUS_ACCEPTANCE=cliBe4 agentbus run --cap --test-broker -- go test ./tests/acceptance/cli -count=1 -timeout 5m`.
