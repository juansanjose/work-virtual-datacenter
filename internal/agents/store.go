package agents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

var ErrConflict = errors.New("conflict")
var ErrNotFound = errors.New("not found")

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", "file:"+url.PathEscape(path)+"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS events (seq INTEGER PRIMARY KEY AUTOINCREMENT,id TEXT NOT NULL UNIQUE,kind TEXT NOT NULL,entity_id TEXT NOT NULL,actor TEXT NOT NULL,data BLOB NOT NULL,created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS records (kind TEXT NOT NULL,id TEXT NOT NULL,data BLOB NOT NULL,PRIMARY KEY(kind,id));
CREATE TABLE IF NOT EXISTS reservations (task_id TEXT PRIMARY KEY,day TEXT NOT NULL,amount REAL NOT NULL CHECK(amount>0),released INTEGER NOT NULL DEFAULT 0);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// ClaimSession prevents the same runtime session from being billed under different report IDs.
func claimSession(tx *sql.Tx, u Usage) error {
	raw, err := list(tx, "usage")
	if err != nil {
		return err
	}
	for _, data := range raw {
		var old Usage
		if err = json.Unmarshal(data, &old); err != nil {
			return err
		}
		if old.SessionID == u.SessionID && old.AgentID == u.AgentID && old.Day == u.Day && old.ID != u.ID {
			return fmt.Errorf("%w: session already has usage report %s", ErrConflict, old.ID)
		}
	}
	return nil
}
func (s *Store) Close() error { return s.db.Close() }

// Bind an engine-observed identity before its first inference result arrives.
func (s *Store) bindRuntimeSession(expected Agent, session string) error {
	if session == "" {
		return fmt.Errorf("empty runtime session")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current Agent
	if err = get(tx, "agents", expected.ID, &current); err != nil {
		return err
	}
	if current.RootTask != expected.RootTask || current.Runtime != expected.Runtime || current.Model != expected.Model || (current.SessionID != "" && current.SessionID != session) {
		return fmt.Errorf("%w: runtime session identity changed", ErrConflict)
	}
	if current.SessionID == session {
		return nil
	}
	current.SessionID = session
	if err = put(tx, NewID(), "agents", current.ID, "runtime-ledger", current); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Message(m Message) (Message, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	var old Message
	err = get(tx, "messages", m.ID, &old)
	if err == nil {
		if old.Author != m.Author || old.Team != m.Team || old.TaskID != m.TaskID || old.Text != m.Text {
			return m, fmt.Errorf("%w: message ID reused", ErrConflict)
		}
		return old, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return m, err
	}
	if err = put(tx, "message:"+m.ID, "messages", m.ID, m.Author, m); err != nil {
		return m, err
	}
	return m, tx.Commit()
}

func get(q interface{ QueryRow(string, ...any) *sql.Row }, kind, id string, out any) error {
	var data []byte
	err := q.QueryRow("SELECT data FROM records WHERE kind=? AND id=?", kind, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
func (s *Store) Get(kind, id string, out any) error { return get(s.db, kind, id, out) }
func list(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, kind string) ([]json.RawMessage, error) {
	rows, err := q.Query("SELECT data FROM records WHERE kind=? ORDER BY id", kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []json.RawMessage{}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		result = append(result, json.RawMessage(data))
	}
	return result, rows.Err()
}
func (s *Store) List(kind string) ([]json.RawMessage, error) { return list(s.db, kind) }

// Projection and event are committed together. A reused key with different bytes is refused.
func put(tx *sql.Tx, eventID, kind, id, actor string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var prev []byte
	var pk, pi string
	err = tx.QueryRow("SELECT kind,entity_id,data FROM events WHERE id=?", eventID).Scan(&pk, &pi, &prev)
	if err == nil {
		if pk != kind || pi != id || string(prev) != string(data) {
			return fmt.Errorf("%w: event key reused for different payload", ErrConflict)
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.Exec("INSERT INTO events(id,kind,entity_id,actor,data,created) VALUES(?,?,?,?,?,?)", eventID, kind, id, actor, data, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO records(kind,id,data) VALUES(?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data", kind, id, data)
	return err
}
func (s *Store) Put(eventID, kind, id, actor string, value any) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = put(tx, eventID, kind, id, actor, value); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateTask(t Task, actor string) error {
	if err := t.Validate(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old Task
	err = get(tx, "tasks", t.ID, &old)
	if err == nil {
		if old.Digest() == t.Digest() {
			return nil
		}
		return fmt.Errorf("%w: task ID already exists", ErrConflict)
	}
	if !errors.Is(err, ErrNotFound) {
		return err
	}
	t.Status = "proposed"
	t.Created = time.Now().UTC()
	t.Updated = t.Created
	t.ApprovalDigest = ""
	t.Attempt = 0
	t.AgentID = ""
	t.WorkflowID = ""
	t.PRURL = ""
	t.Error = ""
	if err = put(tx, "task:create:"+t.ID, "tasks", t.ID, actor, t); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) ApproveTask(id, digest, actor string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var t Task
	if err = get(tx, "tasks", id, &t); err != nil {
		return err
	}
	if t.Digest() != digest {
		return fmt.Errorf("%w: approval does not match task digest", ErrConflict)
	}
	if t.Status == "approved" && t.ApprovalDigest == digest {
		return nil
	}
	if t.Status != "proposed" {
		return fmt.Errorf("%w: task is not proposed", ErrConflict)
	}
	t.ApprovalDigest = digest
	t.Status = "approved"
	t.Updated = time.Now().UTC()
	if err = put(tx, "task:approve:"+id+":"+digest, "tasks", id, actor, t); err != nil {
		return err
	}
	return tx.Commit()
}

func budget(q interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}, day string) (Budget, error) {
	b := Budget{Day: day, LimitUSD: 5, Categories: map[string]BudgetCategory{"implementation": {LimitUSD: 3}, "review": {LimitUSD: 1.5}, "research": {LimitUSD: .5}}}
	raw, err := list(q, "usage")
	if err != nil {
		return b, err
	}
	for _, r := range raw {
		var u Usage
		if err = json.Unmarshal(r, &u); err != nil {
			return b, err
		}
		if u.Day != day {
			continue
		}
		if u.Billing == "account" {
			b.AccountTokens += u.Input + u.Output
			continue
		}
		if u.CostUSD == nil {
			b.UnknownSessions++
		} else {
			b.SpentUSD += *u.CostUSD
			category := usageCategory(u.Model, u.Team)
			bucket := b.Categories[category]
			bucket.SpentUSD += *u.CostUSD
			b.Categories[category] = bucket
		}
	}
	err = q.QueryRow("SELECT COALESCE(SUM(amount),0) FROM reservations WHERE day=? AND released=0", day).Scan(&b.ReservedUSD)
	if err != nil {
		return b, err
	}
	impl := b.Categories["implementation"]
	impl.ReservedUSD = b.ReservedUSD
	b.Categories["implementation"] = impl
	children, err := list(q, "delegations")
	if err != nil {
		return b, err
	}
	for _, raw := range children {
		var child ResearchJob
		if err = json.Unmarshal(raw, &child); err != nil {
			return b, err
		}
		if child.Created.UTC().Format("2006-01-02") == day && childHoldsLease(child.Status) {
			bucket := b.Categories["research"]
			bucket.ReservedUSD += child.ReservedUSD
			b.Categories["research"] = bucket
		}
	}
	for category, bucket := range b.Categories {
		bucket.RemainingUSD = bucket.LimitUSD - bucket.SpentUSD - bucket.ReservedUSD
		b.Categories[category] = bucket
	}
	b.RemainingUSD = b.LimitUSD - b.SpentUSD - b.ReservedUSD
	return b, err
}
func (s *Store) Budget(day string) (Budget, error) { return budget(s.db, day) }

// Waiting for capacity, dependencies or allowance is visible without changing
// the approval or preventing a later tick from admitting the task.
func (s *Store) AdmissionWait(id, detail string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var t Task
	if err = get(tx, "tasks", id, &t); err != nil {
		return err
	}
	if (t.Status != "approved" && t.Status != "changes_requested") || t.Error == detail {
		return nil
	}
	t.Error = detail
	t.Updated = time.Now().UTC()
	if err = put(tx, NewID(), "tasks", id, "scheduler", t); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) taskEffectCurrent(expected Task) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current Task
	if err = get(tx, "tasks", expected.ID, &current); err != nil {
		return err
	}
	var paused bool
	if err = get(tx, "settings", "paused", &paused); err != nil && err != ErrNotFound {
		return err
	}
	if paused || current.Status != expected.Status || current.Attempt != expected.Attempt || current.Digest() != expected.Digest() || current.ApprovalDigest != current.Digest() {
		return fmt.Errorf("%w: task changed or effects are paused", ErrConflict)
	}
	return nil
}

// Admission reserves within the same immediate transaction as the state transition.
func (s *Store) Admit(id string, now time.Time) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	var t Task
	if err = get(tx, "tasks", id, &t); err != nil {
		return t, err
	}
	fix := t.Status == "changes_requested"
	if t.ReviewOnly {
		return t, fmt.Errorf("%w: imported candidate is review-only", ErrConflict)
	}
	if (t.Status != "approved" && !fix) || t.ApprovalDigest != t.Digest() {
		return t, fmt.Errorf("%w: task not approved", ErrConflict)
	}
	var paused bool
	_ = get(tx, "settings", "paused", &paused)
	if paused {
		return t, fmt.Errorf("%w: dispatch paused", ErrConflict)
	}
	for _, id := range t.Dependencies {
		var d Task
		if err = get(tx, "tasks", id, &d); err != nil || d.Status != "completed" {
			return t, fmt.Errorf("%w: dependency %s unfinished", ErrConflict, id)
		}
	}
	running, teams, err := implementationUse(tx, "")
	if err != nil {
		return t, err
	}
	if teams[t.Team] {
		return t, fmt.Errorf("%w: team has an active or unresolved writer", ErrConflict)
	}
	if running+workerSlots(t) > 2 {
		return t, fmt.Errorf("%w: implementation slots occupied", ErrConflict)
	}
	day := now.UTC().Format("2006-01-02")
	b, err := budget(tx, day)
	if err != nil {
		return t, err
	}
	if b.UnknownSessions > 0 || (!fix && b.RemainingUSD < t.EstimateUSD) || (fix && b.RemainingUSD < 0) {
		return t, fmt.Errorf("%w: budget exhausted or unknown metered usage", ErrConflict)
	}
	if (!fix && b.Categories["implementation"].RemainingUSD < t.EstimateUSD) || (fix && b.Categories["implementation"].RemainingUSD < 0) || (t.AllowResearch && b.Categories["research"].RemainingUSD < researchAllowanceUSD) {
		return t, fmt.Errorf("%w: implementation or research budget category exhausted", ErrConflict)
	}
	if fix {
		// Every correction is charged against the original task allowance.
		var spent float64
		usage, e := list(tx, "usage")
		if e != nil {
			return t, e
		}
		for _, row := range usage {
			var u Usage
			if e = json.Unmarshal(row, &u); e != nil {
				return t, e
			}
			var owner Agent
			if e = get(tx, "agents", u.AgentID, &owner); e != nil {
				return t, e
			}
			if owner.RootTask == t.ID && u.CostUSD != nil {
				spent += *u.CostUSD
			}
		}
		if spent >= t.EstimateUSD || t.Attempt >= 3 {
			return t, fmt.Errorf("%w: correction allowance or rounds exhausted", ErrConflict)
		}
		var reservationDay string
		if err = tx.QueryRow("SELECT day FROM reservations WHERE task_id=? AND released=0", t.ID).Scan(&reservationDay); err != nil {
			return t, err
		}
		if reservationDay != day {
			return t, fmt.Errorf("%w: correction requires current-day allowance", ErrConflict)
		}
	} else if _, err = tx.Exec("INSERT INTO reservations(task_id,day,amount) VALUES(?,?,?)", t.ID, day, t.EstimateUSD); err != nil {
		return t, err
	}
	t.Status = "dispatching"
	t.Error = ""
	t.Attempt++
	t.AgentID = fmt.Sprintf("%s-%d", t.ID, t.Attempt)
	t.WorkflowID = fmt.Sprintf("agent-task:%s:%d", t.ID, t.Attempt)
	t.Updated = now.UTC()
	if err = put(tx, fmt.Sprintf("task:admit:%s:%d", t.ID, t.Attempt), "tasks", t.ID, "scheduler", t); err != nil {
		return t, err
	}
	return t, tx.Commit()
}

func (s *Store) RecordUsage(eventID string, u Usage) error {
	if !ValidID(u.ID) || !ValidID(u.AgentID) || u.SessionID == "" || !ValidTeam(u.Team) || u.Input < 0 || u.Output < 0 || u.CacheRead < 0 {
		return fmt.Errorf("invalid usage identity or token counts")
	}
	if _, err := time.Parse("2006-01-02", u.Day); err != nil {
		return fmt.Errorf("invalid usage day")
	}
	if u.Billing != "metered" && u.Billing != "account" {
		return fmt.Errorf("invalid billing method")
	}
	if u.CostKind != "actual" && u.CostKind != "estimated" && u.CostKind != "unavailable" {
		return fmt.Errorf("invalid cost kind")
	}
	if (u.CostKind == "unavailable") != (u.CostUSD == nil) || (u.CostUSD != nil && *u.CostUSD < 0) {
		return fmt.Errorf("cost value inconsistent with kind")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var agent Agent
	if err = get(tx, "agents", u.AgentID, &agent); err != nil {
		return fmt.Errorf("usage agent: %w", err)
	}
	if agent.Team != u.Team || agent.Model != u.Model {
		return fmt.Errorf("usage identity does not match agent")
	}
	var old Usage
	if err = claimSession(tx, u); err != nil {
		return err
	}
	err = get(tx, "usage", u.ID, &old)
	if err == nil {
		if old.AgentID != u.AgentID || old.SessionID != u.SessionID || old.Day != u.Day || old.Billing != u.Billing {
			return fmt.Errorf("%w: usage identity changed", ErrConflict)
		}
		if u.Input < old.Input || u.Output < old.Output || u.CacheRead < old.CacheRead {
			return fmt.Errorf("%w: cumulative usage regressed", ErrConflict)
		}
		if old.CostKind == "actual" && u.CostKind != "actual" {
			return fmt.Errorf("%w: actual cost cannot be replaced by estimate", ErrConflict)
		}
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	if err = put(tx, eventID, "usage", u.ID, u.AgentID, u); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Events(after int64) ([]Event, error) {
	rows, err := s.db.Query("SELECT seq,id,kind,entity_id,actor,data,created FROM events WHERE seq>? ORDER BY seq LIMIT 1000", after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var stamp string
		if err = rows.Scan(&e.Sequence, &e.ID, &e.Kind, &e.EntityID, &e.Actor, &e.Data, &stamp); err != nil {
			return nil, err
		}
		if e.Created, err = time.Parse(time.RFC3339Nano, stamp); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) Transition(id, status, detail, actor string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var t Task
	if err = get(tx, "tasks", id, &t); err != nil {
		return err
	}
	if t.Status == status {
		return nil
	}
	allowed := map[string][]string{"dispatching": {"running", "blocked", "failed", "cancelled"}, "running": {"review", "blocked", "failed", "cancelled"}, "review": {"completed", "changes_requested", "blocked", "cancelled"}, "changes_requested": {"running", "blocked", "cancelled"}, "proposed": {"cancelled"}, "approved": {"cancelled", "blocked"}, "blocked": {"cancelled"}}
	ok := false
	for _, v := range allowed[t.Status] {
		if status == v {
			ok = true
		}
	}
	if !ok {
		return fmt.Errorf("%w: invalid transition %s -> %s", ErrConflict, t.Status, status)
	}
	t.Status = status
	t.Error = detail
	t.Updated = time.Now().UTC()
	if err = put(tx, NewID(), "tasks", id, actor, t); err != nil {
		return err
	}
	// A failed/unknown runtime retains its reservation until usage is reconciled.
	if status == "completed" {
		if _, err = tx.Exec("UPDATE reservations SET released=1 WHERE task_id=?", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Rebuild(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM records"); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO records(kind,id,data) SELECT e.kind,e.entity_id,e.data FROM events e JOIN (SELECT kind,entity_id,MAX(seq) seq FROM events GROUP BY kind,entity_id) latest ON e.seq=latest.seq`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// SetTaskLinks merges publication metadata without overwriting a concurrent state transition.
func (s *Store) SetTaskLinks(id, issue, pr string) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	var t Task
	if err = get(tx, "tasks", id, &t); err != nil {
		return t, err
	}
	if issue != "" {
		if t.IssueURL != "" && t.IssueURL != issue {
			return t, ErrConflict
		}
		t.IssueURL = issue
	}
	if pr != "" {
		if t.PRURL != "" && t.PRURL != pr {
			return t, ErrConflict
		}
		t.PRURL = pr
	}
	t.Updated = time.Now().UTC()
	if err = put(tx, NewID(), "tasks", id, "github-publisher", t); err != nil {
		return t, err
	}
	return t, tx.Commit()
}

// ReconcileLaunch attaches a positively observed existing job without relaunching.
func (s *Store) ReconcileLaunch(id, terminal string) error {
	if terminal == "" {
		return fmt.Errorf("observed terminal required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var t Task
	if err = get(tx, "tasks", id, &t); err != nil {
		return err
	}
	if t.Status != "blocked" || !strings.HasPrefix(t.Error, "launch unresolved:") || t.ApprovalDigest != t.Digest() {
		return ErrConflict
	}
	used, teams, err := implementationUse(tx, t.ID)
	if err != nil {
		return err
	}
	if teams[t.Team] || used+workerSlots(t) > 2 {
		return fmt.Errorf("%w: recovery waits for its resource reservation", ErrConflict)
	}
	var a Agent
	if err = get(tx, "agents", t.AgentID, &a); err != nil {
		return err
	}
	a.TerminalID = terminal
	if err = put(tx, NewID(), "agents", a.ID, "reconciler", a); err != nil {
		return err
	}
	t.Status = "running"
	t.Error = "launch reconciled"
	t.Updated = time.Now().UTC()
	if err = put(tx, NewID(), "tasks", t.ID, "reconciler", t); err != nil {
		return err
	}
	return tx.Commit()
}

func workerSlots(t Task) int {
	if t.AllowResearch {
		return 2
	}
	return 1
}

func (s *Store) touchRuntime(id, terminal string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var a Agent
	if err = get(tx, "agents", id, &a); err != nil {
		return err
	}
	if a.TerminalID != terminal {
		return ErrConflict
	}
	if a.Status != "running" && a.Status != "working" && a.Status != "registered" {
		return nil
	}
	a.Heartbeat = time.Now().UTC()
	if err = put(tx, NewID(), "agents", id, "runtime-observer", a); err != nil {
		return err
	}
	return tx.Commit()
}

// attachRuntime merges launch metadata with the engine's concurrently recorded state.
func (s *Store) attachRuntime(id, terminal string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var a Agent
	if err = get(tx, "agents", id, &a); err != nil {
		return err
	}
	if terminal == "" || (a.TerminalID != "" && a.TerminalID != terminal) {
		return ErrConflict
	}
	a.TerminalID = terminal
	if a.Status == "registered" {
		a.Status = "running"
	}
	a.Heartbeat = time.Now().UTC()
	if err = put(tx, NewID(), "agents", id, "scheduler", a); err != nil {
		return err
	}
	return tx.Commit()
}

// recordRuntimeState updates engine-owned fields without losing concurrently attached Core metadata.
func (s *Store) recordRuntimeState(update Agent) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var a Agent
	if err = get(tx, "agents", update.ID, &a); err != nil {
		return err
	}
	if a.RootTask != update.RootTask || a.Runtime != update.Runtime || a.Model != update.Model || (a.SessionID != "" && a.SessionID != update.SessionID) {
		return ErrConflict
	}
	a.SessionID, a.Activity, a.Heartbeat = update.SessionID, update.Activity, update.Heartbeat
	// A replayed partial stream cannot turn a finished session back into running.
	if a.Status != "completed" && a.Status != "failed" || update.Status == "completed" || update.Status == "failed" {
		a.Status = update.Status
	}
	if err = put(tx, NewID(), "agents", a.ID, "runtime", a); err != nil {
		return err
	}
	return tx.Commit()
}
