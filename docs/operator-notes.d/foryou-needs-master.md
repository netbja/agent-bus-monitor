- **For you lists a `--needs` report only when it is addressed to the person** (foryou-needs-master):
  `agentbus report <agent> --to master --needs answer …` asks master, and no longer appears in busmon's
  For you, triage or Work view, nor counts in `agentbus summary`'s "reports (24 h)"; `--to <person>`
  does. An agent asks master; master asks the person.
