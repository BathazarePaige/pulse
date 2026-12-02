package billing

import (
	"testing"

	"go.temporal.io/sdk/worker"
)

// Every saved history must replay on today's code, command for command. A
// change that breaks one would break the workflows that are running now.
func TestReplay(t *testing.T) {
	replayer := worker.NewWorkflowReplayer()
	replayer.RegisterWorkflow(Lifecycle)
	if err := replayer.ReplayWorkflowHistoryFromJSONFile(nil, "testdata/trial.json"); err != nil {
		t.Fatal(err)
	}
}
