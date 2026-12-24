//go:build !linux

package webserver

import (
	"errors"
	"net"
)

func checkPeerUIDSupport() error {
	return errors.New("PHP-FPM peer UID verification requires Linux")
}

func verifyPeerUID(net.Conn, uint32) error {
	return checkPeerUIDSupport()
}
