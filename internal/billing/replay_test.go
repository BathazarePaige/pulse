package billing

import (
	"path/filepath"
	"testing"

	"go.temporal.io/sdk/worker"
)

// Every saved history must replay on today's code, command for command. A
// change that breaks one would break the workflows that are running now.
func TestReplay(t *testing.T) {
	replayer := worker.NewWorkflowReplayer()
	replayer.RegisterWorkflow(Lifecycle)
	histories, err := filepath.Glob("testdata/*.json")
	if err != nil || len(histories) == 0 {
		t.Fatalf("no saved histories: %v", err)
	}
	for _, history := range histories {
		if err := replayer.ReplayWorkflowHistoryFromJSONFile(nil, history); err != nil {
			t.Fatalf("%s: %v", history, err)
		}
	}
}
