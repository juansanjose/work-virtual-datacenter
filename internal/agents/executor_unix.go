package agents

import (
	"os/user"
	"strconv"
)

func executorGroup() int {
	group, err := user.LookupGroup("vdc-agents")
	if err != nil {
		return 0
	}
	gid, err := strconv.Atoi(group.Gid)
	if err != nil {
		return 0
	}
	return gid
}
