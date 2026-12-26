# redis-to-sqlite

Copies projects of agentbus from Redis to the files of the native broker, which will replace Redis and Docker. For
everyone who installed agentbus with Redis. It is a Go module of its own: agentbus has no migration code.

**Today it only rehearses.** No project can move while a rule of agentbus still needs Redis. The rehearsal
shows that yours would move whole, how long it takes and how large its file is:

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

## Tests

From this folder, on a disposable Redis:

```bash
agentbus run --cap --test-broker -- go test ./... -count=1 -timeout 2m
```

`go build ./...` and `go test ./...` at the repository's root do not reach this module.
