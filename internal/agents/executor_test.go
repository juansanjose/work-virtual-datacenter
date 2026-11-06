package agents

import (
	"strings"
	"testing"
	"time"
)

func TestExecutorDoesNotAcceptArbitraryRootCommands(t *testing.T) {
	s := testStore(t)
	cfg := ExecutorConfig{Runner: "/trusted/runner"}
	for _, args := range [][]string{{"exec", "sh", "-c", "touch /root/pwned"}, {"get", "--json", "t-user-session"}, {"run", "--", "/bin/sh", "evil"}, {"kill", "t-user-session"}} {
		if _, err := executorArgs(s, cfg, args); err == nil {
			t.Fatalf("accepted arbitrary root operation: %v", args)
		}
	}
	task := task("safe-task", "go")
	approve(t, s, task)
	admitted, err := s.Admit(task.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	args, err := executorArgs(s, cfg, []string{"run", "--cwd", "/root", "--label", "arbitrary=bad", "--", cfg.Runner, task.ID})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(args, " "), "/root") || strings.Contains(strings.Join(args, " "), "arbitrary") {
		t.Fatalf("untrusted flags survived: %v", args)
	}
	if args[len(args)-1] != admitted.ID || args[len(args)-2] != cfg.Runner {
		t.Fatalf("wrong reconstructed runner %v", args)
	}
}
