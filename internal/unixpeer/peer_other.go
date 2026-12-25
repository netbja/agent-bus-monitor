//go:build !linux && !darwin

package unixpeer

import "errors"

func ofFD(int) (Peer, error) {
	return Peer{}, errors.New("no peer credentials on this platform")
}
