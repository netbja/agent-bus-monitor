- **Your typed yes to merge leaves a record that any busmon can read** (`{p}:mergequeue:asked`, dev review F1):
  who and when, by PR number and head, kept 25 h. It only serves the screens: `agentbus merge approved` never
  reads it, and a yes whose record could not be written still stands (its audit line says "not marked").
  busmon draws nothing from it yet; that is step F2. Nothing to do after the
  update: with `broker.acl` on, only busmon and admin may write the record, and a broker already in sync refuses
  it to every other user (this change alters no user's rules).
