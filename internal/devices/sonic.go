package devices

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// Sonic drives a SONiC device whose control plane is FRR.
//
// Management path: `docker exec` into the container, because that is the path
// this fabric was verified with, and because the container image ships no sshd
// (netlab's variant does bootstrap one, but that is not assumed here). A
// Netmiko/gNMI-style rollout over SSH is a separate exercise, and claiming it
// without testing it is exactly the kind of thing this repo refuses to do.
type Sonic struct {
	name      string
	container string
	execer    Execer
	vtyshPath string
}

// Execer runs argv with optional stdin and returns combined output. Injectable so
// the driver can be tested without docker.
type Execer interface {
	Exec(ctx context.Context, argv []string, stdin string) (string, error)
}

// DockerExec runs commands with the local docker client.
type DockerExec struct{}

func (DockerExec) Exec(ctx context.Context, argv []string, stdin string) (string, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

// NewSonic builds a driver for one SONiC node.
func NewSonic(name, container string) *Sonic {
	return &Sonic{name: name, container: container, execer: DockerExec{}, vtyshPath: "vtysh"}
}

// WithExecer replaces the command runner (tests).
func (s *Sonic) WithExecer(e Execer) *Sonic { s.execer = e; return s }

func (s *Sonic) Name() string { return s.name }

func (s *Sonic) vtysh(ctx context.Context, args ...string) (string, error) {
	argv := append([]string{"docker", "exec", s.container, s.vtyshPath}, args...)
	return s.execer.Exec(ctx, argv, "")
}

// Snapshot returns the device's running configuration.
func (s *Sonic) Snapshot(ctx context.Context) (string, error) {
	out, err := s.vtysh(ctx, "-c", "show running-config")
	if err != nil {
		return "", fmt.Errorf("snapshot %s: %w: %s", s.name, err, firstLines(out, 3))
	}
	if !strings.Contains(out, "Current configuration") && !strings.Contains(out, "router bgp") {
		return "", fmt.Errorf("snapshot %s: output does not look like a running config: %s", s.name, firstLines(out, 3))
	}
	return out, nil
}

// Apply feeds ordered configuration commands to vtysh in one session.
func (s *Sonic) Apply(ctx context.Context, commands []string) error {
	if len(commands) == 0 {
		return nil
	}
	args := make([]string, 0, len(commands)*2)
	for _, c := range commands {
		args = append(args, "-c", c)
	}
	out, err := s.vtysh(ctx, args...)
	if err != nil {
		return fmt.Errorf("apply on %s: %w: %s", s.name, err, firstLines(out, 5))
	}
	if looksLikeFailure(out) {
		return fmt.Errorf("apply on %s: %w: %s", s.name, ErrRejected, firstLines(out, 5))
	}
	return nil
}

// Restore applies a snapshot through a vtysh configuration session, then proves
// the device matches the snapshot again.
//
// Why not `vtysh -f <file>`: measured on this fabric (SONiC 202511, FRR 10.4.1
// behind mgmtd), `vtysh -f /dev/stdin` reports success -- it even logs
// "[mgmtd] sending configuration" to every daemon -- and leaves the running
// configuration completely unchanged. The drill proved it: after a "successful"
// restore the wrong neighbor AS was still in place and the session stayed down.
// The `-c` session mechanism does change the running config.
//
// Why the re-read afterwards: applying a configuration is not the same as being at
// that configuration, and a rollback that silently rolls nothing back is worse
// than no rollback at all. The comparison below is what caught the `-f` failure.
func (s *Sonic) Restore(ctx context.Context, snapshot string) error {
	// Read where the device is now, so a restore can also take away what appeared since the
	// snapshot was taken. Without this, a rollback of a change that ADDED configuration
	// leaves the addition behind: measured, the device kept an advertised prefix and drift
	// still reported it after a "successful" restore.
	current, err := s.Snapshot(ctx)
	if err != nil {
		return fmt.Errorf("restore on %s: cannot read the current configuration to reconcile against it: %w", s.name, err)
	}
	cmds := ApplySession(current, snapshot)
	if len(cmds) == 0 {
		return fmt.Errorf("restore on %s: snapshot contained no configuration lines", s.name)
	}

	out, err := s.vtysh(ctx, SessionArgs(cmds)...)
	if looksLikeFailure(out) {
		return fmt.Errorf("restore on %s: %w: %s", s.name, ErrRejected, firstLines(out, 5))
	}
	if err != nil {
		return fmt.Errorf("restore on %s: %w: %s", s.name, err, firstLines(out, 3))
	}

	after, err := s.Snapshot(ctx)
	if err != nil {
		return fmt.Errorf("restore on %s: cannot re-read the configuration to verify the restore: %w", s.name, err)
	}
	if diff := configDiff(snapshot, after); diff != "" {
		return fmt.Errorf("restore on %s did not reproduce the snapshot: %s", s.name, diff)
	}
	return nil
}

// configLines turns a captured running config into the list of configuration lines
// to re-apply (the banner, comments and the trailing "end" removed).
func configLines(cfg string) []string {
	return SignificantLines(cfg)
}

// StripVtyshBanner removes vtysh's interactive preamble from a running config so
// the remainder is a valid configuration file. Exported because the drift check
// needs the same rule: vtysh's banner is not configuration and must never be
// reported as drift.
func StripVtyshBanner(cfg string) string {
	lines := strings.Split(strings.ReplaceAll(cfg, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "Current configuration") {
			lines = lines[i+1:]
			break
		}
	}
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	return strings.Join(lines, "\n")
}

// configDiff compares two configurations as sets of significant lines, so
// ordering and blank lines do not produce false negatives.
func configDiff(want, got string) string {
	w, g := lineSet(want), lineSet(got)
	var missing, extra []string
	for l := range w {
		if !g[l] {
			missing = append(missing, l)
		}
	}
	for l := range g {
		if !w[l] {
			extra = append(extra, l)
		}
	}
	if len(missing) == 0 && len(extra) == 0 {
		return ""
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return fmt.Sprintf("%d line(s) missing (e.g. %v), %d unexpected (e.g. %v)",
		len(missing), firstN(missing, 3), len(extra), firstN(extra, 3))
}

// SignificantLines returns the configuration lines that matter when comparing two
// configurations: blank lines, comments and the trailing "end" are skipped, and
// the vtysh banner is stripped first. One implementation on purpose -- the restore
// verification and the drift check must not disagree about what "the same
// configuration" means.
//
// FRR's own header and scope lines are skipped too. They describe the installed
// build rather than configuration this repository manages, so counting them would
// make an FRR version bump look like a configuration change, and would make a
// configuration rendered from the inventory differ from the running configuration
// forever:
//
//	frr version ... / frr defaults ...
//	zebra nexthop-group keep ...
//	service integrated-vtysh-config
//	ip nht resolve-via-default / ipv6 nht resolve-via-default
func isFRROwned(t string) bool {
	for _, p := range []string{
		"frr version ",
		"frr defaults ",
		"zebra nexthop-group keep ",
		"service integrated-vtysh-config",
		"ip nht resolve-via-default",
		"ipv6 nht resolve-via-default",
	} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

func SignificantLines(cfg string) []string {
	var out []string
	for _, l := range strings.Split(StripVtyshBanner(cfg), "\n") {
		t := strings.TrimSpace(l)
		if t == "" || t == "!" || t == "end" || isFRROwned(t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func lineSet(cfg string) map[string]bool {
	set := map[string]bool{}
	for _, l := range SignificantLines(cfg) {
		set[l] = true
	}
	return set
}

func firstN(in []string, n int) []string {
	if len(in) > n {
		return in[:n]
	}
	return in
}

// Sessions parses `show bgp summary`.
//
// The column after Up/Down is FRR's "State/PfxRcd": it holds the number of
// prefixes accepted from the peer when the session is Established, and the state
// name (Idle/Active/Connect) when it is not. So it is parsed as either-or. That
// distinction matters: "Established with 0 prefixes received" is the eBGP-policy
// trap this project has hit twice, and reporting it as a healthy Established
// session would hide exactly the failure the rollout is supposed to catch.
func (s *Sonic) Sessions(ctx context.Context) ([]BGPSession, error) {
	out, err := s.vtysh(ctx, "-c", "show bgp summary")
	if err != nil {
		return nil, fmt.Errorf("sessions on %s: %w: %s", s.name, err, firstLines(out, 3))
	}
	var sessions []BGPSession
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 || fields[1] != "4" {
			continue
		}
		// FRR prints the neighbor as a bare address, or as "description(addr)"
		// when the neighbor has a description -- which netlab's generated config
		// sets, so on this fabric the identifier is "s2(10.1.0.2)". Parsing only
		// for a bare address silently yields zero sessions, which makes every
		// session assertion report "no session" against a perfectly healthy peer.
		peer := fields[0]
		if i := strings.IndexByte(peer, '('); i >= 0 && strings.HasSuffix(peer, ")") {
			peer = peer[i+1 : len(peer)-1]
		}
		if !looksLikeIPv4(peer) {
			continue
		}
		sess := BGPSession{Peer: peer}
		if n, err := strconv.Atoi(fields[9]); err == nil {
			sess.State = "Established"
			sess.PrefixesRcvd = n
		} else {
			sess.State = fields[9]
		}
		if len(fields) > 10 {
			if n, err := strconv.Atoi(fields[10]); err == nil {
				sess.PrefixesSent = n
			}
		}
		sessions = append(sessions, sess)
	}
	return sessions, nil
}

func looksLikeIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if _, err := strconv.Atoi(p); err != nil {
			return false
		}
	}
	return true
}

// Addresses reports interface addresses. It reads the container's own netdev table
// rather than parsing FRR's `show interface`, because SONiC applies routed-port
// addresses to the kernel netdev, and that is the view which actually contains
// them (a lesson from the netlab deploy: CONFIG_DB said up while APPL_DB and the
// netdev said otherwise).
func (s *Sonic) Addresses(ctx context.Context) (map[string]string, error) {
	out, err := s.exec(ctx, "ip", "-4", "-br", "addr")
	if err != nil {
		return nil, fmt.Errorf("addresses on %s: %w", s.name, err)
	}
	result := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		for _, f := range fields[2:] {
			if strings.Contains(f, ".") && strings.Contains(f, "/") {
				result[fields[0]] = f
				break
			}
		}
	}
	return result, nil
}

// exec runs a command inside the container without going through vtysh.
func (s *Sonic) exec(ctx context.Context, args ...string) (string, error) {
	argv := append([]string{"docker", "exec", s.container}, args...)
	return s.execer.Exec(ctx, argv, "")
}

// looksLikeFailure reports whether the device refused something.
//
// The rule comes from FRR's own convention: every message it uses to reject a command starts with a
// percent sign at the beginning of a line. The first version of this function matched a LIST of known
// messages, and a drill falsified it within minutes: `no ip route 10.55.55.0/24 blackhole`, naming a
// route that is not configured, makes FRR print
//
//	% Refusing to remove a non-existent route
//
// and exit 0. The list did not contain that sentence, so the transport reported success, the engine
// logged "applied 3 command(s)", and a rollout was recorded as applied for a change the device had
// refused. A rule derived from the device's convention does not need updating every time FRR learns a
// new way to say no; a list of messages does.
func looksLikeFailure(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "% ") {
			return true
		}
	}
	return false
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, " | ")
}
