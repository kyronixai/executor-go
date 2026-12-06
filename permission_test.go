package executor

import (
	"context"
	"testing"
)

func TestTerminalPermissionGate(t *testing.T) {
	ctx := context.Background()
	kml := `<tool name="terminal"><command>echo "perm ok"</command></tool>`

	// 1. Default behavior without handler: must NOT execute and must return "User declined the permission"
	exec := NewKyronixExecuter()
	res, err := exec.Execute(ctx, kml)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) != 1 || res[0].Success || res[0].Error != "User declined the permission" {
		t.Fatalf("expected declined permission by default, got: %+v", res)
	}

	// 2. Explicit deny
	exec.OnPermissionRequest(func(ctx context.Context, req PermissionRequest) (PermissionDecision, error) {
		if len(req.Options) != 4 {
			t.Fatalf("expected 4 permission options, got %d", len(req.Options))
		}
		return PermissionDeny, nil
	})
	res, _ = exec.Execute(ctx, kml)
	if res[0].Success || res[0].Error != "User declined the permission" {
		t.Fatalf("expected User declined the permission, got: %+v", res)
	}

	// 3. allow_once prompts every time
	promptCount := 0
	exec.OnPermissionRequest(func(ctx context.Context, req PermissionRequest) (PermissionDecision, error) {
		promptCount++
		return PermissionAllowOnce, nil
	})
	res, _ = exec.Execute(ctx, kml)
	if !res[0].Success {
		t.Fatalf("allow_once failed: %+v", res)
	}
	res, _ = exec.Execute(ctx, kml)
	if !res[0].Success || promptCount != 2 {
		t.Fatalf("expected 2 prompts for allow_once, got %d", promptCount)
	}

	// 4. allow_session caches for session and resets on Close()
	promptCount = 0
	exec.OnPermissionRequest(func(ctx context.Context, req PermissionRequest) (PermissionDecision, error) {
		promptCount++
		return PermissionAllowSession, nil
	})
	_, _ = exec.Execute(ctx, kml)
	_, _ = exec.Execute(ctx, kml)
	if promptCount != 1 {
		t.Fatalf("expected 1 prompt for allow_session, got %d", promptCount)
	}
	exec.Close("sess_1")
	_, _ = exec.Execute(ctx, kml)
	if promptCount != 2 {
		t.Fatalf("expected prompt again after Close() reset, got %d", promptCount)
	}

	// 5. Async modal submission via SubmitPermissionDecision
	execAsync := NewKyronixExecuter()
	execAsync.OnPermissionRequest(func(ctx context.Context, req PermissionRequest) (PermissionDecision, error) {
		go func() {
			execAsync.SubmitPermissionDecision(req.RequestID, PermissionAllowOnce)
		}()
		return "", nil
	})
	res, _ = execAsync.Execute(ctx, kml)
	if !res[0].Success {
		t.Fatalf("async SubmitPermissionDecision failed: %+v", res)
	}

	// 6. Scoped allow_always: approving "echo" does not auto-approve "ls"
	execScoped := NewKyronixExecuter()
	var prompted []string
	execScoped.OnPermissionRequest(func(ctx context.Context, req PermissionRequest) (PermissionDecision, error) {
		prompted = append(prompted, req.Command)
		if req.Command == `echo "a"` {
			return PermissionAllowAlways, nil
		}
		return PermissionDeny, nil
	})
	_, _ = execScoped.Execute(ctx, `<tool name="terminal"><command>echo "a"</command></tool>`)
	_, _ = execScoped.Execute(ctx, `<tool name="terminal"><command>echo "b"</command></tool>`)
	resLS, _ := execScoped.Execute(ctx, `<tool name="terminal"><command>ls</command></tool>`)
	if len(prompted) != 2 || resLS[0].Success {
		t.Fatalf("expected scoped allow_always for echo only, prompted=%v resLS=%+v", prompted, resLS)
	}
	rules := execScoped.ExportAlwaysAllowRules()
	if len(rules) != 1 || rules[0] != "terminal:echo" {
		t.Fatalf("unexpected exported rules: %v", rules)
	}
}
