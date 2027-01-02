//go:build !linux && !darwin

package agentcaller

import "errors"

func look(int) (process, error) {
	return process{}, errors.New("this system does not tell what a process is")
}
