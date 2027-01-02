- **The service modes' acceptance tests (`tests/acceptance/servermode`) need root on Linux, and run as seven
  accounts.** Each starts itself again in a mount and a process namespace of its own, where `/etc` is a copy and
  `/run`, `/var/lib`, `/home` and `/usr/local/bin` are empty: no account is made on the machine. So what starts
  the tests, an agent's client for one, is not among the ancestors that the broker reads. The accounts' homes in
  `/etc/passwd` are not their HOME, as `internal/livebroker` keeps a test off an account's own broker. No Redis.
  A step's tests (`smWait` for S1a, `smBroker` for S1b) run when `cmd/agentbus/testdata/servermode-landed` lists it
  (the PR that builds the step adds its line) or when `AGENTBUS_ACCEPTANCE` names it, which also makes a run
  without root fail instead of skipping. A step's check:
  `AGENTBUS_ACCEPTANCE=smBroker agentbus run --cap -- go test ./tests/acceptance/servermode -count=1 -timeout 5m`;
  `smWait` waits for real and needs `-timeout 10m`.
  They passed on a build made to try them, on PR 1456 at `43ded4dd`, and each of these 30 wrong builds failed one:
  a yes from root, from the team or the keeper written in the list by mistake, from whoever is let in; a person
  refused without a system account; a yes in an `ack`, a `create`, after another write, or of a forgotten kind; a
  restore or a deletion by the team; the list read at the connection only; `person` missing on a value, a map, an
  entry, or put on the team's; `sshd` above a person refused, a tunnel let through; `claude` above let through; a
  hidden `/proc` let through, or stopping what is no yes; the socket open to all; a file open to its group; any server
  trusted; two projects of a name, one picked; classic serving another account, not asking who writes, or with a
  0660 socket; a wait that costs a try; a pause that doubles without end. The base itself fails `smWait`.
