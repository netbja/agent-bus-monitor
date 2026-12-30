- **A project is opened where its file says** (native-broker step 6, first part; still no project there). One with a
  `<data home>/agentbus/broker/<project>.db` is on the native broker, any other on Redis; there is no setting. A native project needs no
  Redis, and is refused with `--host` or `--url`, which name one. Never put a file there by hand, nor take one away:
  the project would go on from what Redis last had of it.
