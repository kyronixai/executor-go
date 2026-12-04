package executor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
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
	allowSession bool
	allowAlways  bool
	pending      map[string]chan PermissionDecision
}

func newPermissionManager() *permissionManager {
	return &permissionManager{
		pending: make(map[string]chan PermissionDecision),
	}
}

func (pm *permissionManager) SetHandler(fn PermissionHandler) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.handler = fn
}

func (pm *permissionManager) ResetSession() {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.allowSession = false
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

	pm.mu.RLock()
	if pm.allowAlways || pm.allowSession {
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
		pm.allowSession = true
		pm.mu.Unlock()
		return nil
	case PermissionAllowAlways:
		pm.mu.Lock()
		pm.allowAlways = true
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
