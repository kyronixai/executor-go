package main

import (
	"context"
	"fmt"
	"log"

	"github.com/kyronixai/executor-go"
)

func main() {
	exec := executor.NewKyronixExecutor(".")

	// Register an OnClose callback
	exec.OnClose(func(sessionID string) {
		fmt.Printf("Executor teardown signal received for session: %s\n", sessionID)
	})

	// Sample KML with write_file and read_file tools
	kmlInput := `Let's write a file:
<tool name="write_file">
  <path>test_executor.txt</path>
  <content>Hello from Kyronix Executor for Go!</content>
</tool>

And read it back:
<tool name="read_file">
  <path>test_executor.txt</path>
</tool>`

	fmt.Println("Executing KML tool blocks...")
	results, err := exec.ExecuteKML(context.Background(), kmlInput)
	if err != nil {
		log.Fatalf("Execution error: %v", err)
	}

	for i, r := range results {
		fmt.Printf("[%d] Tool: %s | Success: %t\nOutput: %s\n", i+1, r.Tool, r.Success, r.Output)
	}

	// Trigger Close hook
	exec.Close("sess_demo_123")
}
