- **Master answers about another project, and auto-pop is documented.** The master skill tells
  master to read another project of the host (`projects`, `summary --all`, that project's board,
  requests, verdicts and plan) and never act in it; the concierge window is replaced by busmon's
  chat. It also says which pop roles the dispatcher starts by itself. busmon cannot hold a role
  from auto-pop yet: `auto_pop = "off"` in `roles.toml` does.
