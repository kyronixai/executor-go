package executor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"sync"
)

type PermissionDecision string

const (
	PermissionAllowOnce    PermissionDecision = "allow_once"
	PermissionAllowSession PermissionDecision = "allow_session"
	PermissionAllowAlways  PermissionDecision = "allow_always"
	PermissionDeny         PermissionDecision = "deny"
)

var ErrPermissionDeclined = errors.New("User declined the permission")

type PermissionOption struct {
	Value PermissionDecision `json:"value"`
	Label string             `json:"label"`
}

type PermissionRequest struct {
	RequestID string             `json:"requestId"`
	Tool      string             `json:"tool"`
	Command   string             `json:"command,omitempty"`
	Args      map[string]string  `json:"args,omitempty"`
	Question  string             `json:"question"`
	Options   []PermissionOption `json:"options"`
}

type PermissionHandler func(ctx context.Context, req PermissionRequest) (PermissionDecision, error)

type permissionManager struct {
	mu           sync.RWMutex
	handler      PermissionHandler
	allowSession map[string]bool
	allowAlways  map[string]bool
	pending      map[string]chan PermissionDecision
}

func newPermissionManager() *permissionManager {
	return &permissionManager{
		allowSession: make(map[string]bool),
		allowAlways:  make(map[string]bool),
		pending:      make(map[string]chan PermissionDecision),
	}
}

func permissionScopeKey(tool string, args map[string]string) string {
	if tool == "terminal" {
		fields := strings.Fields(strings.TrimSpace(args["command"]))
		if len(fields) > 0 {
			return "terminal:" + strings.ToLower(fields[0])
		}
		return "terminal"
	}
	return tool
}

func (pm *permissionManager) SetHandler(fn PermissionHandler) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.handler = fn
}

func (pm *permissionManager) ResetSession() {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.allowSession = make(map[string]bool)
}

func (pm *permissionManager) ExportAlwaysAllowRules() []string {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	rules := make([]string, 0, len(pm.allowAlways))
	for k, ok := range pm.allowAlways {
		if ok {
			rules = append(rules, k)
		}
	}
	sort.Strings(rules)
	return rules
}

func (pm *permissionManager) ImportAlwaysAllowRules(rules []string) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	for _, r := range rules {
		if r != "" {
			pm.allowAlways[r] = true
		}
	}
}

func (pm *permissionManager) SubmitDecision(requestID string, decision PermissionDecision) bool {
	pm.mu.RLock()
	ch, ok := pm.pending[requestID]
	pm.mu.RUnlock()
	if !ok {
		return false
	}
	select {
	case ch <- decision:
		return true
	default:
		return false
	}
}

func (pm *permissionManager) CheckCommandPermission(ctx context.Context, tool string, args map[string]string) error {
	if tool != "terminal" && tool != "delete_file" {
		return nil
	}

	scopeKey := permissionScopeKey(tool, args)

	pm.mu.RLock()
	if pm.allowAlways[scopeKey] || pm.allowSession[scopeKey] {
		pm.mu.RUnlock()
		return nil
	}
	handler := pm.handler
	pm.mu.RUnlock()

	if handler == nil {
		return ErrPermissionDeclined
	}

	reqID := randomPermID()
	cmdText := args["command"]
	question := "Allow running command: " + cmdText + "?"
	if tool == "delete_file" {
		cmdText = args["path"]
		question = "Allow deleting: " + cmdText + "?"
	}

	req := PermissionRequest{
		RequestID: reqID,
		Tool:      tool,
		Command:   cmdText,
		Args:      args,
		Question:  question,
		Options: []PermissionOption{
			{Value: PermissionAllowOnce, Label: "Allow this time"},
			{Value: PermissionAllowSession, Label: "Allow for this session"},
			{Value: PermissionAllowAlways, Label: "Always allow"},
			{Value: PermissionDeny, Label: "Deny"},
		},
	}

	ch := make(chan PermissionDecision, 1)
	pm.mu.Lock()
	pm.pending[reqID] = ch
	pm.mu.Unlock()

	defer func() {
		pm.mu.Lock()
		delete(pm.pending, reqID)
		pm.mu.Unlock()
	}()

	decision, err := handler(ctx, req)
	if err != nil {
		return ErrPermissionDeclined
	}

	// If handler returned empty (e.g. async UI modal), wait for SubmitDecision
	if decision == "" {
		select {
		case decision = <-ch:
		case <-ctx.Done():
			return ErrPermissionDeclined
		}
	}

	switch decision {
	case PermissionAllowOnce:
		return nil
	case PermissionAllowSession:
		pm.mu.Lock()
		pm.allowSession[scopeKey] = true
		pm.mu.Unlock()
		return nil
	case PermissionAllowAlways:
		pm.mu.Lock()
		pm.allowAlways[scopeKey] = true
		pm.mu.Unlock()
		return nil
	default:
		return ErrPermissionDeclined
	}
}

func randomPermID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "perm_" + hex.EncodeToString(b)
}
