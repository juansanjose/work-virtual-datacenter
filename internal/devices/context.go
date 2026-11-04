package devices

import "fmt"

// ConfigSessionCommands returns the vtysh command list that applies a configuration in one
// session: the session's own context lines, then the configuration's significant lines,
// then `end` and a write so the change survives a reload.
//
// One implementation on purpose. Restore, the remediation workflow and anything that
// applies a rendered artifact all go through this, because two implementations of "how to
// apply a configuration" would drift apart and the failure mode is silent: measured on this
// fabric, `vtysh -f` reports success (it even logs sending the configuration to every
// daemon) and changes nothing at all. A single transform is also what makes a rendered
// artifact and a snapshot interchangeable as input.
func ConfigSessionCommands(cfg string) []string {
	lines := configLines(cfg)
	if len(lines) == 0 {
		return nil
	}
	cmds := []string{"configure terminal"}
	for _, l := range lines {
		switch l {
		// Context management belongs to the session, not to the configuration. The same
		// rule the significance filter uses, applied to what we send rather than what we
		// compare.
		case "configure terminal", "end", "exit", "exit-address-family":
			continue
		}
		cmds = append(cmds, l)
	}
	if len(cmds) == 1 {
		return nil
	}
	return append(cmds, "end", "write memory")
}

// SessionArgs renders a command list as vtysh arguments.
func SessionArgs(cmds []string) []string {
	args := make([]string, 0, len(cmds)*2)
	for _, c := range cmds {
		args = append(args, "-c", c)
	}
	return args
}

// DescribeCommands is a short human summary of a command list, for error messages.
func DescribeCommands(cmds []string) string {
	if len(cmds) == 0 {
		return "no commands"
	}
	return fmt.Sprintf("%d command(s), first %q", len(cmds), cmds[0])
}
