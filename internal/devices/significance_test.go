package devices

import "testing"

// A rendered configuration and a running configuration must be comparable. FRR's own
// build lines appear in the running config but are not something this repository
// manages, so they are not drift; everything else must still be compared.
func TestFRROwnedLinesAreNotDrift(t *testing.T) {
	running := `Building configuration...

Current configuration:
!
frr version 10.4.1
frr defaults traditional
hostname s1
zebra nexthop-group keep 1
service integrated-vtysh-config
!
interface Ethernet0
 description s1 -> s2 [external]
exit
!
ip nht resolve-via-default
!
ipv6 nht resolve-via-default
!
end`

	rendered := `!
hostname s1
!
interface Ethernet0
 description s1 -> s2 [external]
exit
!`

	got := SignificantLines(running)
	want := SignificantLines(rendered)
	if len(got) != len(want) {
		t.Fatalf("FRR's own lines must not count as significant:\nrunning  %v\nrendered %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d: running %q, rendered %q", i, got[i], want[i])
		}
	}
	if diff := configDiff(rendered, running); diff != "" {
		t.Fatalf("a rendered config must match the running config, got: %s", diff)
	}
}

// The filter must not swallow real configuration that merely starts similarly.
func TestFRROwnedFilterIsNarrow(t *testing.T) {
	kept := []string{
		"router bgp 65001",
		" bgp router-id 10.0.0.1",
		" no bgp ebgp-requires-policy",
		"interface Ethernet0",
		" ip nht resolve-via-default-extra",
	}
	for _, line := range kept {
		if isFRROwned(line) {
			t.Fatalf("%q is configuration and must not be filtered", line)
		}
	}
	dropped := []string{
		"frr version 10.4.1",
		"frr defaults traditional",
		"zebra nexthop-group keep 1",
		"service integrated-vtysh-config",
		"ip nht resolve-via-default",
		"ipv6 nht resolve-via-default",
	}
	for _, line := range dropped {
		if !isFRROwned(line) {
			t.Fatalf("%q is FRR's own output and must be filtered", line)
		}
	}
}
