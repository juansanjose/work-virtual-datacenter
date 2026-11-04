package devices

import (
	"strings"
	"testing"
)

const convergedConfig = `Building configuration...

Current configuration:
!
hostname s1
!
interface Ethernet0
 description s1 -> s2 [external]
exit
!
router bgp 65001
 bgp router-id 10.0.0.1
 no bgp ebgp-requires-policy
 neighbor 10.1.0.2 remote-as 65002
 neighbor 10.1.0.2 description s2
 !
 address-family ipv4 unicast
  network 10.0.0.1/32
  neighbor 10.1.0.2 activate
 exit-address-family
exit
!`

func withStrayPrefix() string {
	return strings.Replace(convergedConfig, "  network 10.0.0.1/32",
		"  network 10.0.0.1/32\n  network 10.1.0.0/30", 1)
}

// The case that started this: an advertisement the intent no longer contains has to be taken
// away, or the artifact is only the source of truth for what to add.
func TestRemovalsTakesAwayWhatIntentDoesNotHave(t *testing.T) {
	got := Removals(withStrayPrefix(), convergedConfig)
	if len(got) != 1 {
		t.Fatalf("expected exactly the stray advertisement, got %+v", got)
	}
	if got[0].Line != "network 10.1.0.0/30" {
		t.Fatalf("wrong line: %+v", got[0])
	}
	// The context is the whole point: a bare `no network ...` at the global level is rejected
	// by FRR as an unknown command, so a removal without its block removes nothing.
	want := []string{"router bgp 65001", "address-family ipv4 unicast"}
	if len(got[0].Context) != len(want) {
		t.Fatalf("context must be the enclosing blocks, got %+v", got[0].Context)
	}
	for i := range want {
		if got[0].Context[i] != want[i] {
			t.Fatalf("context[%d]: got %q, want %q", i, got[0].Context[i], want[i])
		}
	}
	if r := Removals(convergedConfig, convergedConfig); len(r) != 0 {
		t.Fatalf("a converged device must produce no removals, got %+v", r)
	}
}

// A changed value must be overwritten by the intended line, not negated: the `no` form of a
// line that carries a value does not reliably accept the old value, and tearing a statement
// down and rebuilding it is a needless outage on a live session.
func TestRemovalsLeavesAChangedValueToBeOverwritten(t *testing.T) {
	current := strings.Replace(convergedConfig, "neighbor 10.1.0.2 description s2",
		"neighbor 10.1.0.2 description DRIFT", 1)
	if r := Removals(current, convergedConfig); len(r) != 0 {
		t.Fatalf("a changed value must not be negated, got %+v", r)
	}
	current = strings.Replace(convergedConfig, "neighbor 10.1.0.2 remote-as 65002",
		"neighbor 10.1.0.2 remote-as 65999", 1)
	if r := Removals(current, convergedConfig); len(r) != 0 {
		t.Fatalf("a changed ASN must not be negated, got %+v", r)
	}
}

// `no interface Ethernet0` would tear down an interface, and silence about a block is not a
// statement that the block should go.
func TestRemovalsNeverNegatesABlockOpener(t *testing.T) {
	current := convergedConfig + `
interface Ethernet99
 description stray
exit
`
	for _, r := range Removals(current, convergedConfig) {
		if strings.HasPrefix(r.Line, "interface ") {
			t.Fatalf("a block opener must never be negated, got %+v", r)
		}
	}
}

// A negation the intent keeps must not be negated, and a line the device is missing is not a
// removal candidate at all: that is missing configuration, and the intended lines add it.
func TestRemovalsNeverNegatesANegation(t *testing.T) {
	current := convergedConfig + "\n no neighbor 10.1.0.2 send-community extended\n"
	for _, r := range Removals(current, convergedConfig) {
		if strings.HasPrefix(r.Line, "no ") {
			t.Fatalf("an existing negation must not be negated, got %+v", r)
		}
	}
	missing := strings.Replace(convergedConfig, " no bgp ebgp-requires-policy", "", 1)
	if r := Removals(missing, convergedConfig); len(r) != 0 {
		t.Fatalf("a line the device does not have is not a removal, got %+v", r)
	}
}

// Two advertisements are two families, not one value replacing another.
func TestFamilyDistinguishesTwoAdvertisements(t *testing.T) {
	if family("network 10.1.0.0/30") == family("network 10.0.0.1/32") {
		t.Fatal("different prefixes must be different families")
	}
	if family("neighbor 10.1.0.2 description a") != family("neighbor 10.1.0.2 description b") {
		t.Fatal("a description's value must not change its family")
	}
	if family("neighbor 10.1.0.2 description a") == family("neighbor 10.1.0.2 remote-as 65002") {
		t.Fatal("different neighbor keywords must be different families")
	}
	// A value with a fixed key belongs to one family, so a changed value is overwritten
	// instead of being negated with its old text as an argument.
	if family("description s1 -> s2 [external]") != family("description s1 -> s2 [core]") {
		t.Fatal("an interface description is a value, not a key")
	}
	if family("bgp router-id 10.0.0.1") != family("bgp router-id 10.0.0.9") {
		t.Fatal("a router id is a value, not a key")
	}
}

// The whole session has to be executable by vtysh in order, from the global level into the
// right block and back out again.
func TestApplySessionCarriesEachRemovalInItsContext(t *testing.T) {
	cmds := ApplySession(withStrayPrefix(), convergedConfig)
	if len(cmds) == 0 || cmds[0] != "configure terminal" {
		t.Fatalf("a session starts with configure terminal, got %v", cmds[:1])
	}
	if cmds[len(cmds)-1] != "write memory" || cmds[len(cmds)-2] != "end" {
		t.Fatalf("the session must end with end + write memory, got %v", cmds[len(cmds)-2:])
	}
	// Walk the sequence: find the removal and check it is preceded, inside its own block, by
	// end + configure terminal + the context the line lives in.
	idx := -1
	for i, c := range cmds {
		if c == "no network 10.1.0.0/30" {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("the stray advertisement must be withdrawn, got %v", cmds)
	}
	wantBefore := []string{"end", "configure terminal", "router bgp 65001", "address-family ipv4 unicast"}
	if idx < len(wantBefore) {
		t.Fatalf("the removal has no room for its context, got %v", cmds)
	}
	gotBefore := cmds[idx-len(wantBefore) : idx]
	for i := range wantBefore {
		if gotBefore[i] != wantBefore[i] {
			t.Fatalf("removal context: got %v, want %v", gotBefore, wantBefore)
		}
	}
	// And the intended advertisement is still set, before the removal block.
	net := -1
	for i, c := range cmds {
		if c == "network 10.0.0.1/32" {
			net = i
		}
	}
	if net < 0 || net > idx {
		t.Fatalf("the intended lines must come before the removal blocks, got %v", cmds)
	}
}

func TestApplySessionOnAConvergedDeviceIsJustTheConfiguration(t *testing.T) {
	cmds := ApplySession(convergedConfig, convergedConfig)
	for _, c := range cmds {
		if strings.HasPrefix(c, "no network") {
			t.Fatalf("nothing to remove on a converged device, got %v", cmds)
		}
	}
}
