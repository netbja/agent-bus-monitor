- **A code-intel relay says where each language server stands** (dev-review §E1). Each backend in
  `{p}:helpers` has a `phase`: `starting` until it is initialized, `indexing` while a piece of work it
  reports (`$/progress`) is open, else `ready`; a record with none comes from an older relay and reads
  as ready. A backend is in the record from the start of its process, and one that ends by itself
  leaves it at once. The relay writes the record when a phase changes, not at each progress report. It
  now answers a server's own requests with no call in flight: gopls waits for the answer before it
  reports work. An agent's relay takes this at its next start.
