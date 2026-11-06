package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestEventsArgumentsRefuseBeforeConnecting(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{[]string{"tail", "--unknown-flag"}, "flag provided but not defined"},
		{[]string{"unexpected", "--durable", "someone-else"}, "unexpected events argument: unexpected"},
	} {
		t.Run(tc.args[0], func(t *testing.T) {
			previous := os.Stderr
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			os.Stderr = writer
			defer func() { os.Stderr = previous; reader.Close(); writer.Close() }()
			code := eventsTail(tc.args)
			writer.Close()
			output, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			if code != exitError || !strings.Contains(string(output), tc.message) {
				t.Fatalf("code=%d stderr=%q, wanted %q", code, output, tc.message)
			}
		})
	}
}
