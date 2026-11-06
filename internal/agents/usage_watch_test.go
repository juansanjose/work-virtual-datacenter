package agents

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLedgerAndFinalTranscriptShareOneNormalizedUsageRecord(t *testing.T) {
	s := testStore(t)
	a := Agent{ID: "worker", RootTask: "task", Team: "go", Runtime: "hermes", Model: "deepseek"}
	if err := s.Put("register", "agents", a.ID, "test", a); err != nil {
		t.Fatal(err)
	}
	profile := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(profile, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE sessions(id TEXT,started_at REAL,input_tokens INTEGER,output_tokens INTEGER,cache_read_tokens INTEGER,cache_write_tokens INTEGER);INSERT INTO sessions VALUES('session',?,3,2,10,4)`, float64(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	price := TokenPrice{Input: 0.001, Output: 0.002, CacheRead: 0.0001}
	spent, err := observeHermesUsage(s, profile, Task{ID: "task"}, a, price, time.Now().Add(-time.Minute))
	if err != nil || spent < 0.01199 || spent > 0.01201 {
		t.Fatalf("ledger cost %f %v", spent, err)
	}
	var observed Agent
	if err = s.Get("agents", a.ID, &observed); err != nil || observed.SessionID != "session" {
		t.Fatalf("live ledger session missing: %+v %v", observed, err)
	}
	stream := `{"type":"result","exit_code":0,"session_id":"session","tokens":{"input":17,"output":2,"cache_read":10,"cache_write":4}}` + "\n"
	if err = FollowRuntimePriced(s, a, strings.NewReader(stream), filepath.Join(profile, "final.jsonl"), price); err != nil {
		t.Fatal(err)
	}
	rows, err := s.List("usage")
	if err != nil || len(rows) != 1 {
		t.Fatalf("duplicated ledger/final usage: %d %v", len(rows), err)
	}
	_ = os.Remove(filepath.Join(profile, "final.jsonl"))
}
