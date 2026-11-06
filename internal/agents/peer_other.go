//go:build !linux

package agents

import (
	"fmt"
	"net"
)

func executorPeerUID(net.Conn) (uint32, error) {
	return 0, fmt.Errorf("privileged executor requires Linux peer credentials")
}
