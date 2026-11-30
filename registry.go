package executor

import (
	"context"
	"fmt"
	"sync"
)

type ToolHandler func(ctx context.Context, args map[string]string) (output string, err error)

type ToolRegistry struct {
	mu    sync.RWMutex
	tools map[string]ToolHandler
}

func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{
		tools: make(map[string]ToolHandler),
	}
}

func (r *ToolRegistry) Register(name string, handler ToolHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[name] = handler
}

func (r *ToolRegistry) Get(name string) (ToolHandler, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	handler, ok := r.tools[name]
	if !ok {
		return nil, fmt.Errorf("tool '%s' is not registered in executor", name)
	}
	return handler, nil
}

func (r *ToolRegistry) ListTools() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tools := make([]string, 0, len(r.tools))
	for name := range r.tools {
		tools = append(tools, name)
	}
	return tools
}
