- **`Details` on a merge's card in busmon's chat opens the PR in your browser** (`chat-simple-5`, busmon-chat-simple §4.7): its
  "Files changed" page, else the PR's page. It approves nothing and sends nothing; the card stays. The whole link is on the card with
  how it went (`sent to your browser`, `no browser here`, `the browser did not open`), and the button becomes `Copy the link`, which also
  works over SSH: Enter twice opens, then copies. No browser is tried over SSH, or on Linux without a display or `xdg-open`.
  **Only this very PR's page is opened**, in the repository of the checkout's `origin` and on GitHub (`delivery.forge`): any other link is
  shown with `not this PR's page`, and can be copied. A merge with no link opens busmon's merge page, as before; with no room for the
  whole link that page opens too. Its `Link`, and `y` there, are now the changed files when the queue has them: the dispatcher writes them
  (`files_url` in `agentbus merge-queue --json`), so they come once it runs this version.
