package devices

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
)

// scripted stands in for `docker exec`: it returns canned output per command
// substring, and records what was asked for. The sample outputs are copied from
// the live fabric (clab-netlab-s1/s2), not invented.
type scripted struct {
	responses map[string]string
	errs      map[string]error
	calls     [][]string
}

func (s *scripted) Exec(_ context.Context, argv []string, stdin string) (string, error) {
	s.calls = append(s.calls, argv)
	joined := strings.Join(argv, " ")
	// Longest matching key wins. A plain map walk is non-deterministic once one
	// command line matches several keys (a restore session contains both
	// "configure terminal" and "write memory"), which makes tests flaky.
	keys := make([]string, 0, len(s.responses))
	for k := range s.responses {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, k := range keys {
		if strings.Contains(joined, k) {
			return s.responses[k], s.errs[k]
		}
	}
	return "", errors.New("scripted: no response for " + joined)
}

// lastCall returns the argv of the most recent call whose joined form contains sub.
func (s *scripted) lastCall(sub string) []string {
	for i := len(s.calls) - 1; i >= 0; i-- {
		if strings.Contains(strings.Join(s.calls[i], " "), sub) {
			return s.calls[i]
		}
	}
	return nil
}

// showBgpSummaryWithDescription is verbatim output from the netlab fabric. Note
// the neighbor identifier: FRR prints "desc(addr)" when a description is set.
const showBgpSummaryWithDescription = `BGP router identifier 10.0.0.1, local AS number 65001 vrf-id 0
BGP table version 2
RIB entries 3, using 480 bytes of memory

Neighbor        V         AS   MsgRcvd   MsgSent   TblVer  InQ OutQ  Up/Down State/PfxRcd   PfxSnt Desc
s2(10.1.0.2)    4      65002        20        20        2    0    0 00:15:39            1        2 s2

Total number of neighbors 1
`

func TestSessionsParsesDescribedNeighbor(t *testing.T) {
	sc := &scripted{responses: map[string]string{"show bgp summary": showBgpSummaryWithDescription}}
	s := NewSonic("s1", "clab-netlab-s1").WithExecer(sc)

	sessions, err := s.Sessions(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d: %+v", len(sessions), sessions)
	}
	got := sessions[0]
	if got.Peer != "10.1.0.2" {
		t.Errorf("peer: got %q, want 10.1.0.2 (the address inside desc(addr))", got.Peer)
	}
	if got.State != "Established" {
		t.Errorf("state: got %q, want Established (a numeric State/PfxRcd column means up)", got.State)
	}
	if got.PrefixesRcvd != 1 || got.PrefixesSent != 2 {
		t.Errorf("counts: got rcvd=%d sent=%d, want rcvd=1 sent=2", got.PrefixesRcvd, got.PrefixesSent)
	}
}

func TestSessionsParsesDowntimeStateNames(t *testing.T) {
	// When the session is not up, the State/PfxRcd column holds the state name.
	out := `Neighbor        V         AS   MsgRcvd   MsgSent   TblVer  InQ OutQ  Up/Down State/PfxRcd   PfxSnt Desc
10.1.0.2        4      65002         0         0        0    0    0    never       Active        0 N/A
`
	sc := &scripted{responses: map[string]string{"show bgp summary": out}}
	s := NewSonic("s1", "clab-netlab-s1").WithExecer(sc)

	sessions, err := s.Sessions(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sessions) != 1 || sessions[0].State != "Active" || sessions[0].PrefixesRcvd != 0 {
		t.Fatalf("got %+v, want one Active session with 0 prefixes", sessions)
	}
}

// The drill that falsified the first version of looksLikeFailure: asked to remove a route that does
// not exist, FRR prints its own message and exits 0. The transport therefore looks successful, and a
// rollout was recorded as applied for a change the device had refused.
func TestApplyFailsWhenTheDeviceRefusesACommandButVtyshExitsZero(t *testing.T) {
	sc := &scripted{responses: map[string]string{
		"-c configure terminal":               "",
		"no ip route 10.55.55.0/24 blackhole": "% Refusing to remove a non-existent route\n",
	}}
	s := NewSonic("s1", "clab-netlab-s1").WithExecer(sc)

	err := s.Apply(context.Background(), []string{"configure terminal", "no ip route 10.55.55.0/24 blackhole", "end"})
	if err == nil {
		t.Fatal("a refusal that vtysh exits 0 on must still be an error")
	}
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("a refusal must be ErrRejected, so callers do not retry it: %v", err)
	}
	if !strings.Contains(err.Error(), "Refusing to remove") {
		t.Fatalf("the device's own words must survive into the error: %v", err)
	}
}

// The other half of the rule, so it cannot be satisfied by failing everything: a device that says
// nothing has accepted the commands.
func TestApplySucceedsWhenTheDeviceSaysNothing(t *testing.T) {
	sc := &scripted{responses: map[string]string{"-c configure terminal": ""}}
	s := NewSonic("s1", "clab-netlab-s1").WithExecer(sc)

	if err := s.Apply(context.Background(), []string{"configure terminal", "hostname s1", "end"}); err != nil {
		t.Fatalf("a silent device is not a failure: %v", err)
	}
}

func TestRestoreStripsVtyshBanner(t *testing.T) {
	// The banner is what broke the first restore attempt: vtysh -f treats every
	// line as configuration, so "Building configuration..." fails the whole file.
	const runCfg = `Building configuration...

Current configuration:
!
frr version 10.4.1
hostname s1
!
router bgp 65001
 no bgp ebgp-requires-policy
 neighbor 10.1.0.2 remote-as 65002
!
end
`
	sc := &scripted{
		responses: map[string]string{
			"-c show running-config": runCfg,
			"-c configure terminal":  "",
		},
	}
	s := NewSonic("s1", "clab-netlab-s1").WithExecer(sc)

	if err := s.Restore(context.Background(), runCfg); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	sent := strings.Join(sc.lastCall("configure terminal"), " ")
	if strings.Contains(sent, "Building configuration") || strings.Contains(sent, "Current configuration") {
		t.Fatalf("the vtysh banner must not be replayed to the device, sent: %s", sent)
	}
	if !strings.Contains(sent, "neighbor 10.1.0.2 remote-as 65002") {
		t.Fatalf("the restore must carry the configuration lines, sent: %s", sent)
	}
	if !strings.Contains(sent, "-c end -c write memory") {
		t.Fatalf("the restore session must end cleanly and persist, sent: %s", sent)
	}
}

func TestRestoreFailsWhenDeviceRejectsTheSnapshot(t *testing.T) {
	const runCfg = "Building configuration...\n\nCurrent configuration:\n!\nhostname s1\n"
	sc := &scripted{responses: map[string]string{
		"-c configure terminal": "line 4: % Unknown command[4]: nonsense\n",
	}}
	s := NewSonic("s1", "clab-netlab-s1").WithExecer(sc)
	if err := s.Restore(context.Background(), runCfg); err == nil {
		t.Fatal("expected the restore to fail when the device rejects the configuration")
	}
}

func TestRestoreVerifiesTheResultMatchesTheSnapshot(t *testing.T) {
	const before = "Building configuration...\n\nCurrent configuration:\n!\nhostname s1\nrouter bgp 65001\n neighbor 10.1.0.2 remote-as 65002\n"
	// The device came back with a different neighbor ASN: the restore must not
	// report success.
	const after = "Building configuration...\n\nCurrent configuration:\n!\nhostname s1\nrouter bgp 65001\n neighbor 10.1.0.2 remote-as 65999\n"
	sc := &scripted{responses: map[string]string{
		"-c configure terminal":  "",
		"-c show running-config": after,
	}}
	s := NewSonic("s1", "clab-netlab-s1").WithExecer(sc)
	err := s.Restore(context.Background(), before)
	if err == nil {
		t.Fatal("expected a verification failure when the running config does not match the snapshot")
	}
	if !strings.Contains(err.Error(), "did not reproduce the snapshot") {
		t.Fatalf("unexpected error text: %v", err)
	}
}

func TestApplyRejectsDeviceSideErrors(t *testing.T) {
	sc := &scripted{responses: map[string]string{
		"-c configure terminal": "% Unknown command: wibble\n",
	}}
	s := NewSonic("s1", "clab-netlab-s1").WithExecer(sc)
	if err := s.Apply(context.Background(), []string{"configure terminal"}); err == nil {
		t.Fatal("a device-side error must not be reported as a successful apply")
	}
}

func TestSnapshotRejectsNonConfigOutput(t *testing.T) {
	sc := &scripted{responses: map[string]string{
		"-c show running-config": "/bin/sh: 1: sudo: not found\n",
	}}
	s := NewSonic("s1", "clab-netlab-s1").WithExecer(sc)
	if _, err := s.Snapshot(context.Background()); err == nil {
		t.Fatal("expected Snapshot to reject output that is not a running config")
	}
}
