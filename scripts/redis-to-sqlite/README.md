# redis-to-sqlite

Copies projects of agentbus from Redis to the files of the native broker, which will replace Redis and Docker. For
everyone who installed agentbus with Redis. It is a Go module of its own: agentbus has no migration code.

## Rehearse

It changes nothing, and a project can be at work. It shows that yours would move whole, how long it takes and how large its file is:

```bash
cd scripts/redis-to-sqlite
go run . --all          # or: go run . <project>...
```

It needs Go and this repository. It finds Redis as agentbus does (`REDIS_URL`, or the host, the port and the password file). For each project it:

1. reads every record, and writes nothing to Redis; a journal that changes while it is read is read again;
2. writes them to a private temporary file, with the same entry ids, expiries, readers' positions and entries not confirmed;
3. has the native broker's own check read the file, then compares every record with what was read;
4. deletes the file.

`OK` means that nothing differs. `changed in Redis meanwhile` names what agents wrote since the first read: it is normal in a
project at work. `FAILED` names the record, and the exit code is 1.

## Move a project

```bash
agentbus update                       # an agentbus that knows the native broker: the script checks
agentbus broker start                 # once a project here is native: without it, nobody can say that no agent runs the script
agentbus backup --project <project>   # Redis keeps the project too, but a backup is out of reach of a mistake
agentbus down <project>               # and close each busmon that shows it
go run . --move <project>
agentbus up <project>                 # it starts the native broker, then the project
```

It refuses, and changes nothing, when the project has a lease held, a service active, a terminal or an agent alive; when something still
writes to it on Redis; when the native broker has it already; when the installed agentbus is too old to look there; when an agent runs the
script; and while `broker.acl` is on, which the native broker does not have (`--without-acl` accepts that). It copies and compares as the
rehearsal does, looks again that nothing runs, gives the file to the native broker, then compares both sides once more. If Redis changed
in between, the project is taken back and stays on Redis.

Redis is left as it was, and nothing reads the project there any more. **To go back** is to move the file away: what was done since the move is lost.

```bash
agentbus down <project> && agentbus broker stop
mv ~/.local/share/agentbus/broker/<project>.db* <another folder>
agentbus up <project>
```

A busmon left open on the project goes on showing what Redis has. Close it and open it again.

## An old backup, without your Redis

An archive made on Redis holds what only Redis can read, so it goes through one that you start for it and throw away:

```bash
redis-server --port 0 --unixsocket /tmp/old.sock --save '' --daemonize yes
export REDIS_URL=unix:///tmp/old.sock
agentbus restore <archive> --redis-only --project <project>
go run . --move <project>
redis-cli -s /tmp/old.sock shutdown nosave; unset REDIS_URL
```

## Tests

From this folder, on a disposable Redis:

```bash
agentbus run --cap --test-broker -- go test ./... -count=1 -timeout 2m
```

`go build ./...` and `go test ./...` at the repository's root do not reach this module.
