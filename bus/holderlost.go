package bus

// The holder-lost notices' marks in {p}:quota (cleaning-up-agents §6.2):
// one directive to master per episode of a holder build lost, and one
// notice to the person when master was in it. popStranded skips an agent
// whose build carries the first, so master is not told twice.

// HolderLostMark is master's notice of build key's loss.
func HolderLostMark(key string) string { return "holderlost:" + key }

// HolderLostPersonMark is the person's notice that master was lost with
// build key.
func HolderLostPersonMark(key string) string { return "holderlost-person:" + key }
