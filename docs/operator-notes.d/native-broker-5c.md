- **busmon shows the projects of the native broker live** (native-broker step 5, third part; still no project there): on the Projects page (`M`) and
  in the header's `other:`, the broker says which project changed and busmon reads that one again. Projects on Redis are read as before. Until
  the rules are converted, a native project reads `?` for what waits and who works, and busmon refuses to open, suspend or delete it. The
  daily backup waits up to two minutes for a native broker that restarts.
