- **`scripts/redis-to-sqlite` moves a stopped project from Redis to the native broker** with `--move`; without it, it rehearses: a copy to a temporary
  file, every record compared, the file deleted. Redis is never written. Its README has the order of the commands, how to go back, and how an old
  archive goes through a disposable Redis. A module of its own, which `go test ./...` at the root does not reach: run its tests from its folder after a
  change to `broker/`, `bus/`, `service/` or `internal/bothbrokers`.
