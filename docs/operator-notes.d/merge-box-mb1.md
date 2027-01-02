- **Two facts on a merge queue row** (merge-box §3): `adds_nothing`, a clean merge whose tree is the base tip's own, and `size`
  (`files`, `added`, `deleted`, `test_data`), what the head changes since its merge base. `agentbus merge-queue --json` has them
  once the dispatch service runs this version. busmon's merge window shows them (`mb2`); they change no verdict. An absent `size` means it was not read, never zero:
  the pass reads both last, in a quarter of the time it has left, so a slow git costs a size and not the pass.
