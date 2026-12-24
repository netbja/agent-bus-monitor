- **Your typed yes to merge leaves a record that any busmon can read** (`{p}:mergequeue:asked`, dev review F1):
  who and when, by PR number and head, kept 25 h. It only serves the screens: `agentbus merge approved` never
  reads it, and a yes whose record could not be written still stands (its audit line says "not marked").
  busmon draws nothing from it yet; that is step F2. **With `broker.acl` on, run `agentbus acl sync` after the
  update** (`acl check` shows the drift): only busmon and admin may write the record, and until the sync an
  agent's user still can, which could hide a card from For you for 10 minutes once F2 is in, never merge anything.
