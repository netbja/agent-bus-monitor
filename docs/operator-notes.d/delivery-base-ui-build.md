- **A project's delivery base is shown where it is set, offered, and written only by the person (delivery-base-ui, 2026-12-03).**
  - **Where it shows:** `agentbus config --project <p>`'s `delivery.base` row is the project's effective base and its source.
    The machine's value is a note on the same row, and `machine_value` and `machine_source` in the JSON. The key applies at
    the next run of each reader. busmon's Services group shows `Delivery base (this project)` above the machine's row,
    which is relabelled `Delivery base, projects without their own`.
  - **One writer:** `rolecfg.SetDeliveryBase` edits the template's `[delivery] base` line, or inserts the table as
    `TemplateTeam` renders it. It keeps `<p>.toml.prev`, reads the result back, and writes only the bytes the person saw
    in the diff. Its callers are the person's alone: `agentbus delivery-base [<branch> | --unset]` (a terminal, a typed
    `yes`, no `--yes`), busmon's row and For-you dialog (`y` on the diff), and `agentbus init`'s question. Each write
    leaves a `delivery-base` audit line.
  - **The offer:** For you offers a base when the template names none, and either the open PRs all target one other
    branch (the merge queue's new `pr_bases`, read only from a fresh record), or `dev`, `develop` or `development` is
    ahead of the base in local refs. With several ahead, none is chosen for you. `n` keeps the dismissal in
    `<state dir>/offers.json`, per set of branches. `agentbus start` prints the same as one line for a new template.
