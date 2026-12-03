- **The code-intel relay speaks LSP itself (code-intel step 1i, spec §3.1, the person's Q8 A).** It replaces step 1h's
  `gopls mcp` mapping: a Go worktree's backend is plain `gopls` on its stdio (Content-Length JSON-RPC), and the relay
  sends only the LSP methods compiled into it. All six tools work by position (`line` and `column` from 1, the column
  in Unicode characters); `definition` and `references` also take a `symbol`, resolved through `workspace/symbol`, and
  several matches are refused with each listed. Each call first reports what git status says changed on disk since the
  last one; files git ignores are not reported, which the first answer says. `rename` is listed again for every role
  outside `code_intel.read_only_roles`: the relay applies the server's edit itself, only in the caller's own task
  worktree, and refuses the whole edit, writing nothing, for any file outside that worktree (symlinks resolved, a
  nested worktree counting as outside), a file of git's own (`.git`), a create, rename or delete, a non-`file://` URI, a version that does not fit,
  a file git ignores, overlapping edits or a range outside the file. A file changed during the write puts back the
  files already written. `git diff` is the preview. The server's own `workspace/applyEdit` is always answered
  `applied: false`.
