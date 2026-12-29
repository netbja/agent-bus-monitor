- **bus-ease: the scenario that measures each client** (`docs/audits/bus-ease/`, not a command of
  agentbus). `go run docs/audits/bus-ease/run.go plan` says which clients, models and runs would be
  launched, and launches nothing; `run` spends each client's quota and refuses without `--spend`. No
  run starts from 75 % of a window.
