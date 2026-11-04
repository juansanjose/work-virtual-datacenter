package events

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
)

// Client is the NATS/JetStream side of the event path.
//
// It is created by whoever needs to publish or consume (the CLI, the Temporal
// worker), never by workflow code: a workflow must not perform I/O, so publishing
// happens in an activity and consuming happens in the CLI or a worker process.
type Client struct {
	nc *nats.Conn
	js nats.JetStreamContext
}

// Dial connects to the lab's NATS server.
func Dial(url string) (*Client, error) {
	nc, err := nats.Connect(url, nats.Name("vdc"), nats.Timeout(5*time.Second))
	if err != nil {
		return nil, fmt.Errorf("connect to NATS at %s: %w", url, err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("jetstream context: %w", err)
	}
	return &Client{nc: nc, js: js}, nil
}

// Close drains the connection so in-flight acknowledgements are not lost.
func (c *Client) Close() {
	if c != nil && c.nc != nil {
		_ = c.nc.Drain()
		c.nc.Close()
	}
}

// StreamOptions describes the stream the lab expects.
type StreamOptions struct {
	MaxAge     time.Duration
	DupeWindow time.Duration
}

// DefaultStreamOptions is the lab's retention policy: long enough for a stopped
// consumer to catch up over a night, short enough that a runaway publisher cannot
// fill the storage pool quietly.
func DefaultStreamOptions() StreamOptions {
	return StreamOptions{MaxAge: 168 * time.Hour, DupeWindow: 2 * time.Minute}
}

// EnsureStream creates the stream if it is missing, and verifies that an existing
// one has the expected shape. A mismatch is an error rather than a silent
// acceptance: a stream with the wrong storage type or no dedupe window would
// quietly break the guarantees this package promises.
func (c *Client) EnsureStream(opts StreamOptions) error {
	want := &nats.StreamConfig{
		Name:       StreamName,
		Subjects:   []string{SubjectsWildcard},
		Storage:    nats.FileStorage,
		Retention:  nats.LimitsPolicy,
		MaxAge:     opts.MaxAge,
		Duplicates: opts.DupeWindow,
	}
	if _, err := c.js.AddStream(want); err == nil {
		return nil
	} else {
		var apiErr *nats.APIError
		if errors.As(err, &apiErr) && apiErr.ErrorCode == nats.JSErrCodeStreamNameInUse {
			info, ierr := c.js.StreamInfo(StreamName)
			if ierr != nil {
				return fmt.Errorf("stream %s exists but cannot be inspected: %w", StreamName, ierr)
			}
			if info.Config.Storage != nats.FileStorage {
				return fmt.Errorf("stream %s exists with storage %v, expected file storage", StreamName, info.Config.Storage)
			}
			if info.Config.Duplicates != opts.DupeWindow {
				return fmt.Errorf("stream %s exists with a %s dedupe window, expected %s", StreamName, info.Config.Duplicates, opts.DupeWindow)
			}
			return nil
		}
		return fmt.Errorf("ensure stream %s: %w", StreamName, err)
	}
}

// Publish stores an event and returns its stream sequence.
func (c *Client) Publish(ev Event) (uint64, error) {
	subject, err := ev.Subject()
	if err != nil {
		return 0, err
	}
	msgID, err := ev.MessageID()
	if err != nil {
		return 0, err
	}
	data, err := ev.Marshal()
	if err != nil {
		return 0, fmt.Errorf("marshal event %s: %w", ev.ID, err)
	}
	ack, err := c.js.Publish(subject, data, nats.MsgId(msgID))
	if err != nil {
		return 0, fmt.Errorf("publish %s to %s: %w", ev.ID, subject, err)
	}
	return ack.Sequence, nil
}

// ConsumeOptions controls a durable pull consumer.
type ConsumeOptions struct {
	Durable string
	// Subject is the filter subject. Empty means every lab subject. A reaction
	// consumer binds to the one subject it reacts to, so a new event kind cannot
	// silently start driving it.
	Subject string
	Max     int           // stop after N handled events; 0 means run until the context ends
	Wait    time.Duration // how long to wait for the next event before checking the context
}

// Consume reads events through a durable consumer with explicit acknowledgement
// and dispatches them through HandleOne.
//
// It returns the number of events handled, and the first error: an undecodable
// event or a failed handler stops the loop, because both mean a human should look
// before more events are acknowledged.
func (c *Client) Consume(ctx context.Context, opts ConsumeOptions, h Handler) (int, error) {
	if opts.Durable == "" {
		return 0, fmt.Errorf("consume needs a durable consumer name")
	}
	if opts.Wait == 0 {
		opts.Wait = 3 * time.Second
	}
	subject := opts.Subject
	if subject == "" {
		subject = SubjectsWildcard
	}
	sub, err := c.js.PullSubscribe(subject, opts.Durable,
		// The second positional argument is the durable name (passing
		// nats.Durable(...) as well is an error: "option Durable set more than
		// once"). The subscription is deliberately NOT Unsubscribed on exit --
		// measured: an Unsubscribe here removed the durable consumer, so every run
		// started from the beginning of the stream and re-handled events that had
		// already been acknowledged, which looks exactly like a broken ack.
		nats.BindStream(StreamName),
		nats.DeliverAll(),
		nats.ManualAck(),
		nats.AckExplicit(),
		nats.AckWait(30*time.Second),
		nats.MaxDeliver(5),
	)
	if err != nil {
		return 0, fmt.Errorf("durable consumer %q: %w", opts.Durable, err)
	}

	handled := 0
	for {
		if err := ctx.Err(); err != nil {
			return handled, nil
		}
		msgs, err := sub.Fetch(1, nats.MaxWait(opts.Wait))
		if err != nil {
			if errors.Is(err, nats.ErrTimeout) {
				if opts.Max > 0 {
					return handled, nil // drained for this run
				}
				continue
			}
			return handled, fmt.Errorf("fetch: %w", err)
		}
		for _, m := range msgs {
			if err := HandleOne(ctx, natsMsg{m}, h); err != nil {
				return handled, err
			}
			handled++
			if opts.Max > 0 && handled >= opts.Max {
				return handled, nil
			}
		}
	}
}

// natsMsg adapts a NATS message to the Message interface HandleOne takes.
//
// The adapter exists because nats.Msg.Ack takes variadic options and therefore does
// not satisfy a plain Ack() error. Keeping the interface free of NATS types is what
// lets the acknowledgement rule be unit tested without a server.
type natsMsg struct{ m *nats.Msg }

func (n natsMsg) Subject() string { return n.m.Subject }
func (n natsMsg) Data() []byte    { return n.m.Data }

// Ack confirms the acknowledgement with the server before returning.
//
// AckSync blocks until the server has confirmed, instead of firing and forgetting.
// To be precise about the evidence: the redelivery that first looked like a lost ack
// was caused by the consumer being recreated on every run (see Consume), so this is
// belt and braces rather than a proven fix. It costs one round trip per event and
// removes a whole class of "acked but not really" races, which is worth it for a
// path whose entire purpose is not acting twice.
func (n natsMsg) Ack() error { return n.m.AckSync() }

func (n natsMsg) Nak() error { return n.m.Nak() }
