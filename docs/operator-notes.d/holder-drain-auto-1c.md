- **The holder records each terminal's last input (holder-drain-auto 1C).** A terminal's activity
  now carries the last time the holder wrote input to its program: a viewer's bytes (focus
  reports excepted), held bytes at their release, and both writes of a dispatcher submit, but
  never the emulator's answers to the program's own queries. It is stamped on the host's
  monotonic clock, for the drain's idle proof, and on the wall clock, for display. It lives in
  the holder's memory only: a restarted holder starts every terminal at none. An older holder
  does not report it, and its input reads unknown, not none. A failed clock read counts as input
  after any record.
