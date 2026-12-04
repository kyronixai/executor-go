package executor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestGetStepsAndRunAgentLoop(t *testing.T) {
	tmpDir := t.TempDir()
	exec := NewKyronixExecuter(tmpDir)

	kml := `<kyronix>
<plan>
1. Write greeting.txt
2. Read greeting.txt
</plan>
<tool name="write_file">
  <path>greeting.txt</path>
  <content>hello steps</content>
</tool>
<summary>Created greeting.txt</summary>
<status>complete</status>
</kyronix>`

	steps, err := exec.GetSteps(kml)
	if err != nil {
		t.Fatalf("GetSteps failed: %v", err)
	}
	if len(steps) != 4 {
		t.Fatalf("expected 4 steps (plan, tool, summary, status), got %d", len(steps))
	}
	if steps[0].Type != "plan" || len(steps[0].PlanItems) != 2 {
		t.Fatalf("expected plan step first with 2 items, got %+v", steps[0])
	}
	if steps[1].Type != "tool" || steps[1].Tool != "write_file" {
		t.Fatalf("expected write_file tool step second, got %+v", steps[1])
	}

	var emitted []KMLStep
	turnCount := 0
	results, err := exec.RunAgentLoop(context.Background(), "create greeting", func(ctx context.Context, input string) (string, error) {
		turnCount++
		if turnCount == 1 {
			return kml, nil
		}
		return `<kyronix><summary>All done</summary><status>complete</status></kyronix>`, nil
	}, LoopOptions{
		OnStep: func(s KMLStep) {
			emitted = append(emitted, s)
		},
	})
	if err != nil {
		t.Fatalf("RunAgentLoop failed: %v", err)
	}
	if turnCount != 2 {
		t.Fatalf("expected 2 turns, got %d", turnCount)
	}
	if len(results) != 1 || !results[0].Success {
		t.Fatalf("expected 1 successful tool result, got %+v", results)
	}
	if len(emitted) == 0 || emitted[0].Type != "plan" {
		t.Fatalf("expected plan emitted first, got %+v", emitted)
	}

	data, err := os.ReadFile(filepath.Join(tmpDir, "greeting.txt"))
	if err != nil || string(data) != "hello steps" {
		t.Fatalf("unexpected file content: %q", string(data))
	}
}
