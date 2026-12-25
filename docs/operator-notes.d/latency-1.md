- **The person's follow-up does not wait for the 60 s wake window (latency-1).** One prompt per agent per
  60 s still holds, except for an entry with `human=yes` once the agent has drained since its last wake: it
  is reserved on the next pass, one early wake per drain. The wake record's `drained` field keeps that fact
  when a later pass moves the progress marks (a cleared queue, a message held during a turn). `reserveWake`
  is unchanged: `Decide` sets `Early`, and the loop asks the script for the age it read instead of 60 s, so
  the lease, a pause and a newer wake still refuse. `human` proves nothing: a forged one gains that one
  earlier wake per drain.
