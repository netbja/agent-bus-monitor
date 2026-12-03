- **Shift+C's quota thresholds are one table, the Quotas group (quota-settings §9):** after
  Services, rows Default then each provider a usage reader reads, columns warn, drain and hold.
  - **An inherited cell is a dim `·`, never 0.** The detail line under the table gives what
    applies, from the dispatcher's own resolution.
  - **Read-only cells:** a value set in the env, or in busmon's project's `[project.<p>]` or
    `[project.<p>.quota.<provider>]`, shows muted with `set elsewhere`; the per-project cell shows
    the machine value in the detail line.
  - **Folded providers:** those no usage reader reads sit behind `N without usage reader`; enter
    unfolds them.
  - **Editing:** enter edits a cell, enter again writes it and esc cancels. An empty input or 0,
    backspace, or d clears it back to inherit, with no y.
  - **Check before writing:** a write that would put warn ≤ drain ≤ hold out of order is refused
    in one line naming the provider and each level's origin, and nothing is written. The check
    covers the machine-wide set, busmon's project and every project that has a table in
    config.toml. A break already on disk is shown (`← order broken`), never repaired, and does not
    block an unrelated edit. The check runs under config.toml's lock, on the file as it is then:
    every writer of config.toml takes that lock, an flock on its directory, so two busmon editing at
    once never both pass checks that break the order together.
  - **The suggestion:** when two Default levels are equal, a dim line suggests 80 / 90 / 95.
    Nothing is written for it, and the registry's defaults are unchanged (Q9 open).
  - **Unchanged:** the config keys are the same, nothing is migrated, and `H` still opens History
    on this page.
