- **A retro yes is proven like a merge yes (retro-peer-approval §6.4, step 1).** When you answer
  `yes` to a retro row on busmon's ask page, busmon also writes `{p}:retroyes:<task>-p<n>-<ask>`
  (only busmon may, under the broker ACL) holding the digest of the question it showed you. With
  `broker.acl` on, `retro route` counts a row as accepted only with that proof, for the person who
  answered and the row's text as it is now: an agent's answer in your name, or a row rewritten
  after your yes, reads `unverified`, never accepted. With the ACL off nothing is proven and the
  check stays as before (your choice for peer mode, Q1). A yes typed outside busmon (the CLI)
  carries no proof. The proof lives as long as the ask (7 days).
