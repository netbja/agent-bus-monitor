//go:build !linux && !darwin

package agentcaller

func look(int) (process, error) { return process{}, errNotOurs }
