package devices

import (
	"context"
	"fmt"
	"strings"
)

// RIB returns the received BGP table, one line per route. The table is returned as
// text lines rather than parsed structs on purpose: the assertion that matters is
// "does this prefix appear in what the device learned", and FRR's summary line
// ("Displayed N routes and M total paths") is the count worth quoting in evidence.
func (s *Sonic) RIB(ctx context.Context) ([]string, error) {
	out, err := s.vtysh(ctx, "-c", "show bgp ipv4 unicast")
	if err != nil {
		return nil, fmt.Errorf("rib on %s: %w: %s", s.name, err, firstLines(out, 3))
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.Contains(l, "Displayed ") || strings.Contains(l, "/") {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

// Displayed parses FRR's own summary line, e.g.
// "Displayed 2 routes and 2 total paths". Both numbers are returned so a caller
// can assert on the path count, not just the route count.
func (s *Sonic) Displayed(ctx context.Context) (routes, paths int, err error) {
	lines, err := s.RIB(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, l := range lines {
		if strings.Contains(l, "Displayed ") {
			_, err := fmt.Sscanf(strings.TrimSpace(l), "Displayed %d routes and %d total paths", &routes, &paths)
			return routes, paths, err
		}
	}
	return 0, 0, fmt.Errorf("rib %s: no 'Displayed' summary line in output", s.name)
}
