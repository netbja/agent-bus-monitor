- **The holder drain's acceptance tests (`tests/acceptance/holderdrain`) run the built `agentbus`, from two
  builds, on real holders.** Each test has a machine of its own under `/tmp/hd*`: its HOME, run directory and
  checkout, no service manager, `agentbus fake-client` as `claude`, the disposable test broker. Linux only (they
  read the clients in `/proc`). A step's tests (`drD1` to `drD3`) run when
  `holderdrain/testdata/acceptance-landed` lists it (the PR that builds the step adds its line) or when
  `AGENTBUS_ACCEPTANCE` names it, and skip otherwise. A step's check:
  `AGENTBUS_ACCEPTANCE=drD1 agentbus run --cap --test-broker -- go test ./tests/acceptance/holderdrain -count=1 -timeout 5m`.
  `drD2` needs `-timeout 15m`: one of its tests waits the 3 minutes that a drain gives a client to prove
  itself, and each drain looks at the background work for 11 s first. `drD3` runs busmon too, in a terminal
  emulator beside the real holders.
