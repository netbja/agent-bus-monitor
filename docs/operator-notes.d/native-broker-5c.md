- **busmon shows the projects of the native broker live** (native-broker step 5, third part; still no project there): on the Projects page (`M`) and
  in the header's `other:`, the broker says which project changed and busmon reads that one again. Projects on Redis are read as before. What waits
  and who works are read too, now that the streams' rules are converted. busmon still refuses to open, suspend or delete a native project. The
  daily backup waits up to two minutes for a native broker that restarts.
