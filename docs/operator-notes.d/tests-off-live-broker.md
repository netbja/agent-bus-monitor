- **A test never reaches the live native broker** (`internal/livebroker`). The broker's folder of the account
  is refused wherever it is listed, opened, served or dialled, in a test binary, in what one starts, and under
  `agentbus run --test-broker`. `AGENTBUS_TEST_LIVE_BROKER` carries the folders; it is no setting. Never set it
  for a service: that service would refuse this host's projects.
