package agents

import (
	"bytes"
	"testing"
)

func TestCheckOutputIsDrainedAndRetainedWithinBrokerLimit(t *testing.T) {
	output := boundedTail{limit: 64 << 10}
	flood := bytes.Repeat([]byte("x"), 8<<20)
	if n, err := output.Write(flood); n != len(flood) || err != nil {
		t.Fatalf("process output not drained: %d %v", n, err)
	}
	if _, err := output.Write([]byte("final check error")); err != nil {
		t.Fatal(err)
	}
	data := output.Bytes()
	if len(data) != 64<<10 || !bytes.HasSuffix(data, []byte("final check error")) {
		t.Fatalf("lost bounded final output: %d", len(data))
	}
}
