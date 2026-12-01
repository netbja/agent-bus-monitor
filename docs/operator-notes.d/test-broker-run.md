- **`agentbus run --cap --test-broker -- <command>` brings its own test broker** (verdict-inconclusive
  §7.4): a fresh `redis-server` in `.tb-<pid>` under the working directory (unix socket, or
  127.0.0.1 on a free port when the path is too long), `AGENTBUS_TEST_REDIS_URL` set for the command,
  stopped and removed however it ends; refused (exit 2) with a preset `AGENTBUS_TEST_REDIS_URL`, no
  `redis-server`, the production broker as target, or no PING in 5 s. Reviewer-codex's sandbox adopts
  it with codex-sandbox-network part 1.
