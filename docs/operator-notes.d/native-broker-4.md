- **The native broker has its service, and nothing installs it yet** (native-broker step 4). `agentbus up` starts it only
  when this machine has a project on it (`<data home>/agentbus/broker/<project>.db`), and none can be made there yet.
  `agentbus broker status` says what answers, its service and its projects; `start`, `stop`, `restart` and `remove` are the
  person's, refused inside an agent, and `remove` keeps the projects' files. One per host: `agentbus-broker.service`,
  `dev.agentbus.broker` under launchd (in `~/Library/LaunchAgents`, so it starts at login), or a detached
  supervisor with neither (log: `<state home>/agentbus/logs/broker.log`). The health check `native-broker` reads "not used on this machine" until then.
  `agentbus update` and its rollback restart it when it runs; `setup uninstall` offers to remove it.
