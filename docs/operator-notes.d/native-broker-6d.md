- **`AGENTBUS_TEST_MIRROR=1` runs the tests of `bus/` on both brokers**: each operation is done on Redis, then on a native file with the same
  records, and what differs is printed (`docs/testing-redis.md`). The copy itself is now `internal/bothbrokers`, which the script and these tests share;
  no program links it (`TestNoProgramKnowsBothBrokers`). A test where several write at once past the brokers goes in `manyWriters` (`bus/mirror_test.go`).
