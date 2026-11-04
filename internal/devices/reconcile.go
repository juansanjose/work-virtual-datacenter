package devices

import (
	"sort"
	"strings"
)

// family returns the configuration "key" a line belongs to, without the value that can change.
//
// Two lines in the same family replace each other: sending the intended one overwrites the
// current one, and negating the current one is both unnecessary and risky (the `no` form of a
// line that carries a value does not always accept the old value as an argument). Two lines in
// different families are different statements, so a current line whose family the intended
// configuration never mentions is configuration the device holds that intent does not.
//
// The default is the whole line, which is the conservative direction: `network 10.1.0.0/30` and
// `network 10.0.0.1/32` are two different advertisements, not one value replacing another, so
// each is its own family and each can be taken away on its own.
func family(t string) string {
	f := strings.Fields(t)
	switch {
	case len(f) >= 3 && f[0] == "neighbor":
		// neighbor <address> <keyword> ...: the value can change, the key cannot.
		return f[0] + " " + f[1] + " " + f[2]
	case len(f) >= 2 && f[0] == "bgp":
		// bgp <option> [value]: the option is the key.
		return f[0] + " " + f[1]
	case len(f) >= 2 && f[0] == "description":
		// An interface (or other) description is a value with a fixed key; a changed
		// description must be overwritten, not negated with its old text as an argument.
		return "description"
	}
	return t
}

// removable reports whether a line is a leaf whose negation is meaningful.
//
// Block openers are not: `no interface Ethernet0` tears down an interface, and the intended
// configuration's silence about a block is not a statement that the block should go away.
// Session context lines are not configuration at all.
func removable(t string) bool {
	if strings.HasPrefix(t, "no ") {
		return false // negating a negation is a different statement, not the removal of one
	}
	for _, p := range []string{
		"interface ", "router ", "address-family ", "hostname ", "route-map ", "line ",
		"exit", "end", "configure ", "write ",
	} {
		if strings.HasPrefix(t, p) {
			return false
		}
	}
	return true
}

// Removal is one line to take away, together with the block it lives under.
//
// The context is not decoration: measured on this fabric, a bare `no network 10.1.0.0/30`
// issued at the global configuration level is rejected by FRR with "Unknown command", because
// the statement only exists inside `router bgp` -> `address-family ipv4 unicast`. A removal
// that loses its context does not remove anything.
type Removal struct {
	// Line is the configuration line to negate.
	Line string
	// Context is the chain of block openers the line lives under, outermost first.
	Context []string
}

// Removals walks the current configuration, tracking which block each line lives in, and
// returns the lines the intended configuration does not account for.
//
// This is what makes an intended state the source of truth in both directions instead of only
// for what it adds. Measured before it existed: reverting the inventory converged the artifacts
// and the intended state while the device kept `network 10.1.0.0/30`, and deploying the reverted
// artifact reported success with drift still reporting the extra line.
//
// It is deliberately conservative, because a configuration session cannot be undone and a wrong
// `no` can take out a session or an interface:
//
//   - only lines whose family the intended configuration never mentions, so a changed value is
//     overwritten by the intended line rather than negated;
//   - never a line that opens a block;
//   - never a line that is already a negation.
func Removals(current, intended string) []Removal {
	want := map[string]bool{}
	for _, l := range SignificantLines(intended) {
		want[family(l)] = true
	}

	type frame struct {
		indent int
		line   string
	}
	var stack []frame
	var out []Removal

	text := StripVtyshBanner(strings.ReplaceAll(current, "\r\n", "\n"))
	for _, raw := range strings.Split(text, "\n") {
		t := strings.TrimSpace(raw)
		if t == "" || t == "!" {
			continue
		}
		switch t {
		case "end":
			stack = nil
			continue
		case "exit", "exit-address-family":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if isFRROwned(t) {
			continue
		}
		// Indentation is what says which block a line is in: FRR's running config nests by
		// one space per level, so everything shallower than this line is its context.
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if removable(t) && !want[family(t)] {
			ctx := make([]string, 0, len(stack))
			for _, f := range stack {
				ctx = append(ctx, f.line)
			}
			out = append(out, Removal{Line: t, Context: ctx})
		}
		stack = append(stack, frame{indent: indent, line: t})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out
}

// ApplySession returns the commands that bring a device from its current configuration to the
// intended one in a single session: the intended configuration, then a block per removal, then
// the session's end and a write.
//
// Each removal block starts with `end` + `configure terminal` so it begins from the global
// level. The context lines of the intended configuration are deliberately not replayed (they
// are the session's business, not the configuration's), so after the intended lines the session
// is inside whatever block was last opened, and a removal has to be issued in the block its
// line lives in rather than wherever the session happens to be.
func ApplySession(current, intended string) []string {
	base := ConfigSessionCommands(intended)
	if len(base) == 0 {
		return nil
	}
	removals := Removals(current, intended)
	if len(removals) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(removals)*4)
	out = append(out, base[:len(base)-2]...)
	for _, r := range removals {
		out = append(out, "end", "configure terminal")
		out = append(out, r.Context...)
		out = append(out, "no "+r.Line)
	}
	// The session already ended for the last removal block, so only the write is left to do
	// plus the closing `end` the rest of the code expects.
	out = append(out, base[len(base)-2:]...)
	return out
}
