package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/lease"
)

// lockCmd inspects and manages the fabric's device leases.
//
// A rollout takes these itself; the operator-facing half exists because two things need a human: a
// lease taken for maintenance (so a deployment knows to stay off a device), and a lease left behind
// by a rollout that died, which is visible here before its TTL expires rather than looking like a
// mysterious refusal.
func lockCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: vdc lock {list|take|release} [flags]")
		return exitError
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		return lockList(rest)
	case "take":
		return lockTake(rest)
	case "release":
		return lockRelease(rest)
	default:
		fmt.Fprintf(os.Stderr, "error: unknown lock subcommand %q\n", sub)
		return exitError
	}
}

func lockFlags(name string) (*flag.FlagSet, *string, *multiFlag, *string, *time.Duration) {
	fs := flag.NewFlagSet("lock "+name, flag.ContinueOnError)
	dir := fs.String("dir", lease.DefaultDir, "where leases live")
	owner := fs.String("owner", "", "who holds it (required for take and release)")
	ttl := fs.Duration("ttl", 30*time.Minute, "how long the lease is good for")
	devices := &multiFlag{}
	fs.Var(devices, "device", "device to lock (repeatable)")
	return fs, dir, devices, owner, ttl
}

func lockList(args []string) int {
	fs, dir, _, _, _ := lockFlags("list")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	held, err := lease.List(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	now := time.Now()
	if len(held) == 0 {
		fmt.Printf("no leases in %s\n", *dir)
		return exitOK
	}
	for _, l := range held {
		state := "held"
		if l.Expired(now) {
			state = "EXPIRED (takeable)"
		}
		note := ""
		if l.StolenFrom != "" {
			note = fmt.Sprintf(" (taken over from %s)", l.StolenFrom)
		}
		fmt.Printf("%-6s %-8s %s since %s, until %s%s\n", l.Device, state, l.Owner,
			l.Taken.UTC().Format(time.RFC3339), l.Expires.UTC().Format(time.RFC3339), note)
	}
	return exitOK
}

func lockTake(args []string) int {
	fs, dir, devices, owner, ttl := lockFlags("take")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if *owner == "" || len(*devices) == 0 {
		fmt.Fprintln(os.Stderr, "error: --owner and at least one --device are required")
		return exitError
	}
	if _, err := lease.AcquireAll(*dir, *owner, *ttl, *devices, time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "refused: %v\n", err)
		return exitValidation
	}
	fmt.Printf("leased %s to %s until %s\n", strings.Join(*devices, ", "), *owner,
		time.Now().Add(*ttl).UTC().Format(time.RFC3339))
	return exitOK
}

func lockRelease(args []string) int {
	fs, dir, devices, owner, _ := lockFlags("release")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if *owner == "" || len(*devices) == 0 {
		fmt.Fprintln(os.Stderr, "error: --owner and at least one --device are required")
		return exitError
	}
	if err := lease.Release(*dir, *owner, *devices); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitValidation
	}
	fmt.Printf("released %s\n", strings.Join(*devices, ", "))
	return exitOK
}

// multiFlag collects a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}
