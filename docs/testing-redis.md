# Redis integration tests

Plain `go test ./... -count=1` does not connect to Redis: integration cases skip
unless `AGENTBUS_TEST_REDIS_URL` explicitly names an isolated disposable broker.
The application settings `REDIS_URL`, `REDIS_HOST`, `REDIS_PORT` and default port
6380 do not opt tests in. An explicitly configured but unreachable broker fails
the tests rather than silently skipping them.

Example with an independently started, isolated Unix-socket Redis:

```sh
AGENTBUS_TEST_REDIS_URL=unix:///tmp/agentbus-test/redis.sock agentbus run --cap -- go test ./... -count=1 -timeout 25m
```

Or let the runner start one for the run (verdict-inconclusive §7.4):

```sh
agentbus run --cap --test-broker -- go test ./... -count=1 -timeout 25m
```

`--test-broker` starts `redis-server` in a fresh 0700 folder under the working directory
(`.tb-<pid>`, a unix socket there, or `127.0.0.1` on a free port when the socket path would pass
104 bytes), sets `AGENTBUS_TEST_REDIS_URL` for the command, and stops the broker and removes the
folder however the command ends (exit, failure, the time cap). It refuses (exit 2) when
`AGENTBUS_TEST_REDIS_URL` is already set, `redis-server` is not on `PATH`, the target would be the
broker agentbus itself reaches (`REDIS_URL`, else `REDIS_HOST`/`REDIS_PORT`), or the broker does
not answer PING within 5 s. A `GOCACHE`, `TMPDIR` or `GOTMPDIR` it cannot write is moved into the
folder, named on stderr. Each run's broker is fresh: no stale broker, no state left by a probe.

The suite runs under `agentbus run --cap` (agent-resource-limits §6): a memory cap
taken from the machine's size and 30 minutes by default (`limits.command_memory`, `limits.command_time`), the whole run killed at either, never a
neighbour pane. `-timeout 25m` keeps Go's own deadline under the cap, so a hung test names itself
before the cap fires. A mutant run narrows both: `--mem 4G --time 5m`. Only
`limits.command_slots` runs go at once on a machine; one more waits, and exits 75, not run, after
`limits.command_wait`. Under a holder the memory
cap is `RLIMIT_AS`, which `-race` exceeds: a race run needs `--mem off`, allowed only where the
person set `limits.command_memory = "off"`.

The dedicated setting overrides ambient `REDIS_URL` for tests and their child
processes. It is an operator assertion of isolation, not detection of production:
never point it at an existing project's broker. Do not use `docker compose up`
against a shared installation merely to satisfy tests. Test keys are temporary;
cleanup does not make using a production broker acceptable.

## The live native broker

A test never reaches the native broker of the account it runs as: neither its folder
(`~/.local/share/agentbus/broker`, or the one `XDG_DATA_HOME` names), which holds this host's projects,
nor its service (the systemd unit, the launchd job, the supervisor's lock).
`internal/livebroker` refuses them in a test binary and in what one starts, whatever `HOME` says, and
`--test-broker` marks its whole command with `AGENTBUS_TEST_LIVE_BROKER`, the paths not to touch. A
program started without that variable is known by the processes above it, and what was live by the
environment they were started with, on Linux only. The real `systemctl` or `launchctl` is never asked to
change the broker's service in a test, whatever its home: a test of that gives the manager a `Runner` of its own.
`testredis.Configure` gives a test an empty data home. One that starts a Redis of its own sets
`XDG_DATA_HOME` itself, else it fails with `that is the live native broker of this account`.

`scripts/redis-to-sqlite` is a module of its own, which `./...` leaves out: run its tests from its folder.

The guard regression intentionally includes one skipped subtest to verify that
an ambient production URL cannot opt tests in. With an isolated broker configured,
all other integration tests must run; do not count a run with skipped integration
cases as full validation.

## The rules' tests on the native broker too

```sh
AGENTBUS_TEST_MIRROR=1 agentbus run --cap --test-broker -- go test ./bus -run 'Plan|Board' -v -count=1 -timeout 28m
```

Each operation the rules ask of Redis is then done on the native broker as well, and a difference fails the run (native-broker-design
§10). The whole takes most of an hour on 4 cores (`TestRelayLikeTheOldScripts` alone, 13 minutes), and about 15 minutes with `TMPDIR=/dev/shm`
and four runs at a time. Give each run a part of the tests with `-run`: a run past `limits.command_time` is killed. Run it after a
change to `broker/`, `broker/sqlitebroker` or `broker/redisbroker`. The line `mirror: …` at the end says how many operations were compared, and why others were not:
`go test` shows it only with `-v`, or when the run fails. A run that compared none passes too, so read it. `broker.acl` may be on.

## Validation of the guard (2026-09-20)

- `go build ./...` and `go vet ./...`: passed with a writable temporary
  `GOCACHE`; no buildvcs override was needed.
- With empty `AGENTBUS_TEST_REDIS_URL` and ambient `REDIS_URL` set to
  `redis://production.invalid:6380`, `go test ./... -count=1` passed:
  157 test/subtest pass events, 71 skip events, zero failures, five packages.
  The skips include integration cases and the intentional guard probe.
- The same no-opt-in suite also passed with `-race` (157 pass events, 71 skips).
- With an explicit unavailable Unix endpoint, `TestRequestLifecycle` failed
  with `explicit test Redis unavailable`, rather than skipping or falling back.
- No live broker was used. Shell integration tests were not changed or run.
- Full isolated integration validation was outstanding at that point: starting a
  local server was refused at Unix socket bind (`Operation not permitted`), and
  the local `redis-server` executable identifies as Valkey 9.0.5, not Redis 8.

## Full isolated integration validation (2026-09-20, Claude)

Run on a **fresh disposable** `redis:8-alpine` container (`redis_version:8.6.3`,
empty on start, bound to `127.0.0.1:6392`, removed afterwards) — never the
configured broker on 6380.

| Run | Configuration | Result |
| --- | --- | --- |
| A | no opt-in, ambient `REDIS_URL=redis://production.invalid:6380` | 157 pass, **71 skip**, 0 fail, 5 packages |
| B | `AGENTBUS_TEST_REDIS_URL` = disposable Redis 8, same ambient URL | 227 pass, **1 skip**, 0 fail |
| C | `AGENTBUS_TEST_REDIS_URL=unix:///nonexistent/redis.sock` | **FAIL** — `explicit test Redis unavailable: dial unix /nonexistent/redis.sock: connect: no such file or directory` |
| D | run B with `-race` | 227 pass, **1 skip**, 0 fail |

Counts include subtests. Run A reproduces the earlier 157/71 exactly, which
cross-checks the counting method. In runs B and D the single remaining skip is
`TestAmbientRedisDoesNotOptIn/requires_explicit_endpoint` — the intentional guard
probe, and nothing else. `go build ./...` and `go vet ./...` pass.

Isolation was verified from the other side as well: after the runs the configured
broker on 6380 still listed only its five real projects, and a `SCAN` for
throwaway `t*:cmd` test projects there returned nothing.

What this does **not** establish: that the operator-supplied endpoint is
disposable — the variable is an assertion, not a detection. It also says nothing
about the shell suites, which neither changed nor ran here.

The environment variable is an explicit operator opt-in, not an automatic proof
that the selected server is disposable. Rollback is a Git revert, but restores
unsafe production-default test connections; keep test execution isolated.
