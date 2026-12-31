- **A start of a pop role that the broker refuses is recorded, and tried again after a minute** (undelivered-role
  R1). `{p}:autopop` says `declined` with `the start was refused: <error>`, which `gate-owed` and Needs you read,
  and the pass goes on: one role's refusal no longer delays the other agents' wakes. A `NOPERM` there means that
  the running dispatcher asks for a right its broker user does not have: compare `agentbus service stale` and
  `agentbus acl check`. When the record is refused too, the dispatcher's log has both errors, once a minute.
  The acceptance tests are in `tests/acceptance/undelivered`; `dispatch/testdata/acceptance-landed` lists the
  steps that hold. A step's check:
  `AGENTBUS_ACCEPTANCE=urR1 agentbus run --cap --test-broker -- go test ./tests/acceptance/undelivered -count=1 -timeout 25m`.
