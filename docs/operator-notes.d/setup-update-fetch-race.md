- **`./setup.sh update` never runs `git pull`.** It fetches (three tries: a fetch can lose a ref
  lock to an agent's fetch in the same checkout), then `git merge --ff-only @{upstream}`. `git pull`
  merges what FETCH_HEAD marks for merge, and an agent's `git fetch` there rewrites FETCH_HEAD
  between pull's fetch and its merge: "fatal: Cannot fast-forward to multiple branches"
  (setup-update-fetch-race). A branch with no upstream is refused before any fetch.
