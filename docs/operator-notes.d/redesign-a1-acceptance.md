- **The acceptance tests of the redesign's Board (`uxB1`, `uxB2`, `uxB3`) are in `tests/acceptance/busmon`**
  (`ux_b1_test.go` to `ux_b3_test.go`, what they read on the screen in `ux_helpers_test.go`). The older tests whose
  rule changes ask `inForce` which one to hold. They run when `cmd/busmon/testdata/acceptance-landed` lists the PR (the
  PR that builds it adds its line) or when `AGENTBUS_ACCEPTANCE` names it, and skip otherwise. A PR's check:
  `AGENTBUS_ACCEPTANCE=uxB1 agentbus run --cap --test-broker -- go test ./tests/acceptance/busmon -count=1 -timeout 25m`.
