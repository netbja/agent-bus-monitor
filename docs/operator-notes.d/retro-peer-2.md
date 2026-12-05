- **A retro row carries its exact text (retro-peer-2).** `retro propose` wants each row's change
  as a patch under the table (`Patch <n>:` and a fenced diff of the file on the base). It checks
  the patch with one parser and with `git apply --check` against `origin/<base>`, then files it
  with its digest. The person's ask shows the patch, so the yes binds those lines.
  - `retro show` prints each row's digest and patch. It reads an accepted row as `unverified`
    whenever its text is not the one approved, whatever the retro's state.
  - docs runs `agentbus retro apply <task>` instead of writing the words. It branches
    `retro/<task>` from the base and commits each accepted row's patch alone, with the trailers
    `Retro`, `Retro-Digest` and `Approved-By`. A file that moved on the base is a conflict to
    report, not applied.
  - A retro filed before this update has no patches: `retro apply` applies none of its rows, and a
    fresh retro proposes them again.
