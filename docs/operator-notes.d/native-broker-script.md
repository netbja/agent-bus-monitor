- **`scripts/redis-to-sqlite` rehearses the move of projects from Redis to the native broker**: it copies each to a temporary file, compares every
  record and deletes the file. It writes nothing to Redis and moves nothing yet. A module of its own, which `go test ./...` at the root does not
  reach: run its tests from its folder after a change to `broker/sqlitebroker`'s schema.
