package events

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// fakeMsg lets the acknowledgement rule be tested without a NATS server.
type fakeMsg struct {
	subject string
	data    []byte
	acks    int
	naks    int
	ackErr  error
	nackErr error
}

func (f *fakeMsg) Subject() string { return f.subject }
func (f *fakeMsg) Data() []byte    { return f.data }
func (f *fakeMsg) Ack() error      { f.acks++; return f.ackErr }
func (f *fakeMsg) Nak() error      { f.naks++; return f.nackErr }

func mustMarshal(t *testing.T, ev Event) []byte {
	t.Helper()
	b, err := ev.Marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestRolloutMessageIDIsStablePerExecution(t *testing.T) {
	at := time.Date(2026, 11, 4, 11, 0, 0, 0, time.UTC)
	a := NewRolloutCompleted("change-1", "vdc-rollout:change-1", "run-1", true, false, nil, at)
	b := NewRolloutCompleted("change-1", "vdc-rollout:change-1", "run-1", true, false, nil, at.Add(time.Minute))
	idA, err := a.MessageID()
	if err != nil {
		t.Fatalf("message id: %v", err)
	}
	idB, err := b.MessageID()
	if err != nil {
		t.Fatalf("message id: %v", err)
	}
	if idA != idB {
		t.Fatalf("the same execution reported twice must produce one dedupe key: %q vs %q", idA, idB)
	}
	// A different execution of the same change is a different event.
	c := NewRolloutCompleted("change-1", "vdc-rollout:change-1#2", "run-2", true, false, nil, at)
	idC, _ := c.MessageID()
	if idC == idA {
		t.Fatalf("a new execution must not reuse the previous dedupe key: %q", idC)
	}
}

func TestRolloutEventRequiresAWorkflowID(t *testing.T) {
	ev := Event{ID: "rollout:", Kind: KindRolloutCompleted, At: time.Now()}
	if _, err := ev.MessageID(); err == nil {
		t.Fatal("a rollout event without a workflow id cannot be deduplicated and must be rejected")
	}
}

func TestDriftMessageIDTracksTheObservationNotTheTime(t *testing.T) {
	at := time.Date(2026, 11, 4, 11, 0, 0, 0, time.UTC)
	a := NewDriftDetected("s1", []string{"missing: neighbor 10.1.0.2 remote-as 65002", "unexpected: neighbor 10.1.0.2 remote-as 65999"}, at)
	// Same drift, different order and a later check: one event, not one per run.
	b := NewDriftDetected("s1", []string{"unexpected: neighbor 10.1.0.2 remote-as 65999", "missing: neighbor 10.1.0.2 remote-as 65002"}, at.Add(10*time.Minute))
	idA, err := a.MessageID()
	if err != nil {
		t.Fatalf("message id: %v", err)
	}
	idB, err := b.MessageID()
	if err != nil {
		t.Fatalf("message id: %v", err)
	}
	if idA != idB {
		t.Fatalf("identical drift must deduplicate regardless of line order or time: %q vs %q", idA, idB)
	}
	// Different drift is a different event.
	c := NewDriftDetected("s1", []string{"unexpected: hostname hacked"}, at)
	idC, _ := c.MessageID()
	if idC == idA {
		t.Fatalf("changed drift must produce a new dedupe key: %q", idC)
	}
	// A different device is a different event.
	d := NewDriftDetected("s2", []string{"unexpected: hostname hacked"}, at)
	idD, _ := d.MessageID()
	if idD == idC {
		t.Fatalf("drift on another device must produce a new dedupe key: %q", idD)
	}
}

func TestSubjectMapping(t *testing.T) {
	cases := map[string]string{
		KindRolloutCompleted: SubjectRolloutCompleted,
		KindDriftDetected:    SubjectDriftDetected,
	}
	for kind, want := range cases {
		got, err := Event{Kind: kind}.Subject()
		if err != nil || got != want {
			t.Fatalf("kind %s: got %q, %v; want %q", kind, got, err, want)
		}
	}
	if _, err := (Event{Kind: "nonsense"}).Subject(); err == nil {
		t.Fatal("an unknown kind must not map to a subject")
	}
}

func TestHandleOneAcksOnlyOnSuccess(t *testing.T) {
	ev := NewRolloutCompleted("c", "wf-1", "run-1", true, false, nil, time.Now())
	msg := &fakeMsg{subject: SubjectRolloutCompleted, data: mustMarshal(t, ev)}

	if err := HandleOne(context.Background(), msg, func(context.Context, Event) error { return nil }); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if msg.acks != 1 || msg.naks != 0 {
		t.Fatalf("a handled event must be acked once: acks=%d naks=%d", msg.acks, msg.naks)
	}
}

func TestHandleOneNaksOnHandlerFailure(t *testing.T) {
	ev := NewRolloutCompleted("c", "wf-2", "run-2", false, true, []string{"verification failed"}, time.Now())
	msg := &fakeMsg{subject: SubjectRolloutCompleted, data: mustMarshal(t, ev)}

	err := HandleOne(context.Background(), msg, func(context.Context, Event) error {
		return errors.New("downstream workflow could not be started")
	})
	if err == nil {
		t.Fatal("a handler failure must be reported")
	}
	if msg.naks != 1 || msg.acks != 0 {
		t.Fatalf("an unhandled event must be nacked so it is redelivered: acks=%d naks=%d", msg.acks, msg.naks)
	}
	if !strings.Contains(err.Error(), "redelivered") {
		t.Fatalf("the error should say the event will be redelivered: %v", err)
	}
}

func TestHandleOneAcksAPoisonMessageAndSaysSo(t *testing.T) {
	msg := &fakeMsg{subject: SubjectDriftDetected, data: []byte("{not json")}
	err := HandleOne(context.Background(), msg, func(context.Context, Event) error {
		t.Fatal("the handler must not be called for an undecodable event")
		return nil
	})
	if err == nil {
		t.Fatal("an undecodable event must be reported")
	}
	if msg.acks != 1 || msg.naks != 0 {
		t.Fatalf("a poison message must be acked (so it cannot loop forever) but reported: acks=%d naks=%d", msg.acks, msg.naks)
	}
}

func TestHandleOneRejectsAnEventWithNoID(t *testing.T) {
	msg := &fakeMsg{subject: SubjectDriftDetected, data: []byte(`{"kind":"drift.detected","device":"s1"}`)}
	err := HandleOne(context.Background(), msg, func(context.Context, Event) error { return nil })
	if err == nil {
		t.Fatal("an event with no id cannot be deduplicated and must be rejected")
	}
	if msg.acks != 1 || msg.naks != 0 {
		t.Fatalf("invalid events are poison and must be acked while being reported: acks=%d naks=%d", msg.acks, msg.naks)
	}
}
