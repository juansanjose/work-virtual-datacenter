package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/events"
)

const defaultNATSAddress = "nats://127.0.0.1:4222"

// eventsTail consumes the durable stream and prints what arrives.
//
// The handler here prints and returns nil, which means "durably handled" and the
// event is acknowledged. That is honest for a tail command but it is NOT the real
// handoff rule: a production consumer should ack only after the workflow that owns
// the reaction has been started, which is what docs/events.md describes.
func eventsTail(args []string) int {
	fs := flag.NewFlagSet("events tail", flag.ContinueOnError)
	addr := fs.String("nats", defaultNATSAddress, "NATS server URL")
	durable := fs.String("durable", "vdc-agent", "durable consumer name (acknowledgements are remembered per name)")
	max := fs.Int("max", 0, "stop after N events (0 = until the context ends)")
	wait := fs.Duration("wait", 3*time.Second, "how long to wait for the next event")
	idle := fs.Duration("idle-timeout", 15*time.Second, "give up after this long with no events (0 = never)")
	if err := fs.Parse(args); err != nil {
		return exitError
	}

	c, err := events.Dial(*addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	defer c.Close()
	if err := c.EnsureStream(events.DefaultStreamOptions()); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}

	ctx := context.Background()
	if *idle > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *idle)
		defer cancel()
	}

	handled, err := c.Consume(ctx, events.ConsumeOptions{Durable: *durable, Max: *max, Wait: *wait},
		func(_ context.Context, ev events.Event) error {
			fmt.Printf("%s  %-18s %-6s %s\n", ev.At.Format(time.RFC3339), ev.Kind, ev.Device, ev.Detail)
			if ev.ChangeID != "" || ev.WorkflowID != "" {
				fmt.Printf("    change=%s outcome=%s workflow=%s run=%s\n", ev.ChangeID, ev.Outcome, ev.WorkflowID, ev.RunID)
			}
			return nil
		})
	fmt.Printf("handled %d event(s) as durable consumer %q\n", handled, *durable)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitError
	}
	return exitOK
}
