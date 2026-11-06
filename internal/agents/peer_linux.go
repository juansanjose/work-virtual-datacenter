package agents

import (
	"fmt"
	"net"
	"syscall"
)

func executorPeerUID(connection net.Conn) (uint32, error) {
	local, ok := connection.(*net.UnixConn)
	if !ok {
		return 0, fmt.Errorf("Unix peer required")
	}
	raw, err := local.SyscallConn()
	if err != nil {
		return 0, err
	}
	var credential *syscall.Ucred
	var lookupErr error
	if err = raw.Control(func(fd uintptr) {
		credential, lookupErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if lookupErr != nil {
		return 0, lookupErr
	}
	return credential.Uid, nil
}
