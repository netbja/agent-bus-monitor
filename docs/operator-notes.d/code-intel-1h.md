- **The code-intel relay starts gopls (code-intel step 1h, spec §3 r12).** `agentbus code-intel mcp` now runs a backend
  for a worktree with `go.mod` at its root: `gopls mcp`, found on the relay's `PATH`, under `agentbus code-intel watch`
  and §6's memory guard. In soft mode it still starts nothing, because `code_intel.soft_memory_ok` comes with the
  launcher step. Its tool mapping is compiled per backend kind, never read from a setting. On Go, `symbols` needs a
  `query` (gopls's `go_search`). `references` takes a `symbol` (`Foo`, `T.M`, `lib.Bar`; gopls's
  `go_symbol_references`), not a position. `definition` and `references` take a position or a symbol, one of the
  two. `definition`, `callers` and `implementations` answer that gopls has none, with a hint, and start nothing.
  `rename` is listed for no role until the relay applies a rename itself (spec Q8). A coder's `rename` call answers
  `the gopls backend has no rename: use your editor's tools and git diff`.
