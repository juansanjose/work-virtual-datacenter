// Package events is the lab's durable event path: NATS JetStream with stable
// message IDs, explicit acknowledgement and idempotent handling.
//
// The rules this package exists to enforce are the ones in docs/events.md:
//
//   - every event carries a stable ID derived from what it describes (never a
//     timestamp, never a random value), so a replayed event deduplicates in the
//     stream instead of being acted on twice;
//   - an event is acknowledged only after the handler has durably accepted it, so
//     a crash between the two means redelivery rather than a silently lost change;
//   - redelivery is expected, so handlers must be idempotent and must key on the
//     event ID.
//
// The acknowledgement policy lives in HandleOne, which takes the small Message
// interface rather than a NATS type, so the rule can be tested without a server.
package events

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	// StreamName is the single stream the lab uses for its own events.
	StreamName = "VDC_EVENTS"
	// SubjectsWildcard captures every lab subject.
	SubjectsWildcard = "vdc.>"

	SubjectRolloutCompleted = "vdc.rollout.completed"
	SubjectDriftDetected    = "vdc.drift.detected"
	SubjectDeviceQuarantine = "vdc.device.quarantined"

	KindRolloutCompleted  = "rollout.completed"
	KindDriftDetected     = "drift.detected"
	KindDeviceQuarantined = "device.quarantined"
)

// Event is one observation worth keeping.
type Event struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	ChangeID   string    `json:"changeId,omitempty"`
	Device     string    `json:"device,omitempty"`
	WorkflowID string    `json:"workflowId,omitempty"`
	RunID      string    `json:"runId,omitempty"`
	Outcome    string    `json:"outcome,omitempty"`
	Detail     string    `json:"detail,omitempty"`
	At         time.Time `json:"at"`
}

// Subject maps the event kind to its subject.
func (e Event) Subject() (string, error) {
	switch e.Kind {
	case KindRolloutCompleted:
		return SubjectRolloutCompleted, nil
	case KindDriftDetected:
		return SubjectDriftDetected, nil
	case KindDeviceQuarantined:
		return SubjectDeviceQuarantine, nil
	default:
		return "", fmt.Errorf("unknown event kind %q", e.Kind)
	}
}

// MessageID derives the deduplication key (the Nats-Msg-Id).
//
// It is derived from what the event describes, so it is stable across retries of
// the same observation and different when the observation changes:
//
//   - a rollout is keyed by its workflow ID, because one change ID may legitimately
//     be attempted again in a new execution, while a replayed report of the SAME
//     execution must not create a second event;
//   - drift is keyed by device plus a hash of the differing lines, so a periodic
//     drift check that keeps seeing the same drift publishes one event, and the
//     event is new again as soon as the drift changes or clears.
func (e Event) MessageID() (string, error) {
	switch e.Kind {
	case KindRolloutCompleted:
		if e.WorkflowID == "" {
			return "", fmt.Errorf("rollout event needs a workflow id: it is the dedupe key")
		}
		return "rollout:" + e.WorkflowID, nil
	case KindDriftDetected:
		if e.Device == "" {
			return "", fmt.Errorf("drift event needs a device: it is the dedupe key")
		}
		return "drift:" + e.Device + ":" + shortHash(e.Detail), nil
	case KindDeviceQuarantined:
		if e.Device == "" {
			return "", fmt.Errorf("quarantine event needs a device: it is the dedupe key")
		}
		// Keyed by device plus the reason, so quarantining a device twice for the
		// same reason is one event, while a new reason is a new event.
		return "quarantine:" + e.Device + ":" + shortHash(e.Detail), nil
	default:
		return "", fmt.Errorf("unknown event kind %q", e.Kind)
	}
}

// Validate rejects an event that could not be routed or deduplicated.
func (e Event) Validate() error {
	if strings.TrimSpace(e.ID) == "" {
		return fmt.Errorf("event has no id")
	}
	if e.At.IsZero() {
		return fmt.Errorf("event %s has no timestamp", e.ID)
	}
	if _, err := e.Subject(); err != nil {
		return err
	}
	if _, err := e.MessageID(); err != nil {
		return err
	}
	return nil
}

// Marshal renders the event payload.
func (e Event) Marshal() ([]byte, error) { return json.Marshal(e) }

// Decode parses an event payload.
func Decode(data []byte) (Event, error) {
	var e Event
	if err := json.Unmarshal(data, &e); err != nil {
		return Event{}, err
	}
	return e, nil
}

// NewRolloutCompleted builds the event for a finished rollout.
func NewRolloutCompleted(changeID, workflowID, runID string, applied, rolledBack bool, failures []string, at time.Time) Event {
	outcome := "failed"
	switch {
	case applied && !rolledBack:
		outcome = "applied"
	case rolledBack:
		outcome = "rolled-back"
	}
	ev := Event{
		ID:         "rollout:" + workflowID,
		Kind:       KindRolloutCompleted,
		ChangeID:   changeID,
		WorkflowID: workflowID,
		RunID:      runID,
		Outcome:    outcome,
		At:         at,
	}
	if len(failures) > 0 {
		n := len(failures)
		if n > 3 {
			n = 3
		}
		ev.Detail = strings.Join(failures[:n], " | ")
	}
	return ev
}

// NewDriftDetected builds the event for a device whose running configuration no
// longer matches what was captured as intended.
func NewDriftDetected(device string, differences []string, at time.Time) Event {
	sorted := append([]string{}, differences...)
	sort.Strings(sorted)
	return Event{
		ID:     "drift:" + device,
		Kind:   KindDriftDetected,
		Device: device,
		Detail: strings.Join(sorted, " | "),
		At:     at,
	}
}

// NewDeviceQuarantined builds the event for a device that failed remediation
// repeatedly and is no longer being retried automatically.
func NewDeviceQuarantined(device, reason string, at time.Time) Event {
	return Event{
		ID:     "quarantine:" + device,
		Kind:   KindDeviceQuarantined,
		Device: device,
		Detail: reason,
		At:     at,
	}
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

// Handler reacts to one event.
//
// Returning nil means "durably handled": the event is acknowledged only then.
// Returning an error causes a negative acknowledgement so JetStream redelivers it,
// which is why handlers must be idempotent -- they will see the same event again,
// and the event ID is the key to deduplicate on.
type Handler func(ctx context.Context, ev Event) error

// Message is the part of a JetStream message this package needs. It exists so the
// acknowledgement rule can be tested without a server.
type Message interface {
	Subject() string
	Data() []byte
	Ack() error
	Nak() error
}

// HandleOne decodes and dispatches a single message.
//
// The acknowledgement policy, deliberately explicit:
//
//   - handler succeeded   -> Ack   (the handoff is durable)
//   - handler failed      -> Nak   (redeliver; the handler must be idempotent)
//   - payload invalid     -> Ack   (and report it: a poison message must not loop
//     forever, and it must not be silent either)
func HandleOne(ctx context.Context, m Message, h Handler) error {
	ev, err := Decode(m.Data())
	if err != nil {
		_ = m.Ack()
		return fmt.Errorf("undecodable event on %s (acked as poison): %w", m.Subject(), err)
	}
	if err := ev.Validate(); err != nil {
		_ = m.Ack()
		return fmt.Errorf("invalid event on %s (acked as poison): %w", m.Subject(), err)
	}
	if err := h(ctx, ev); err != nil {
		_ = m.Nak()
		return fmt.Errorf("handler failed for %s (nacked, will be redelivered): %w", ev.ID, err)
	}
	if err := m.Ack(); err != nil {
		return fmt.Errorf("ack %s: %w", ev.ID, err)
	}
	return nil
}
