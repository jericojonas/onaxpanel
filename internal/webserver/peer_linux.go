//go:build linux

package webserver

import (
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

func checkPeerUIDSupport() error {
	return nil
}

func verifyPeerUID(conn net.Conn, expected uint32) error {
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("connection is not a Unix socket")
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return err
	}
	var credentials *unix.Ucred
	var credentialErr error
	if err := raw.Control(func(fd uintptr) {
		credentials, credentialErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return err
	}
	if credentialErr != nil {
		return credentialErr
	}
	if credentials.Uid != expected {
		return fmt.Errorf("unexpected peer UID %d", credentials.Uid)
	}
	return nil
}
