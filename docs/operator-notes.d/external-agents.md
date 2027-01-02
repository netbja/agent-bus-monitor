- **External agents** (`agentbus external`, `broker/external`): an agent that agentbus did not start connects to the
  native broker over TLS on 127.0.0.1, with a pass. Who is let in is `externals.json` in the broker's folder, which the
  broker alone writes; the port is chosen at the first `add`, kept, and closed when nobody is left.
  - `AGENT_BUS_AGENT=<name>` with a pass of that name uses it, always, in any terminal. Nothing looks for a project's
    file then, nor at Redis: the broker says what there is. So never give an external agent a role's name (`add` refuses one).
  - `external.Check` is an allow-list on raw requests. A new kind of record must be put in `Open` or `Closed`
    (`bus/external_test.go` fails otherwise); a command that writes one more field to an open kind is refused to
    external agents until `Check` takes it, and the broker's log says so.
  - `add` on a name already let in is refused: `--replace` ends its pass, and gives the right and projects of that command.
  - It gives no verdict, so `agentbus challenge` refuses it as a target. An answer of the person is carried to a new
    ask only with the same question, its title and context included: else give it a new id. `needs` goes to agents only.
  - `broker/external/gate.go` lists what each record may hold. A new field that an external agent's command writes is
    refused until it is listed there; `TestTakingPart` is where to add the command.
  - `add` and `remove` go through the broker's check of the calling process, as a typed yes does: an agent's shell is refused.
  - A limit: a program of the same account can read a pass or edit `externals.json`. The gate holds what runs in a
    sandbox or on another machine.
