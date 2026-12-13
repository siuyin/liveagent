// Package reg dispatches Gemini Live model tool calls to
// application-registered handlers by name.
package reg

import (
	"fmt"
	"sort"
)

// Handler executes one model tool call. args is the model's argument map
// (already JSON-decoded); the returned map is sent back to the model as the
// tool response. Returning an error sends {"error": err.Error()} instead.
type Handler func(args map[string]any) (map[string]any, error)

// Tool registers a handler under the name the model calls it by. The
// matching function declaration belongs in cfg.Config.Tools.
type Tool struct {
	Name    string
	Handler Handler
}

// Reg dispatches model tool calls to registered handlers by name.
type Reg struct {
	handlers map[string]Handler
}

// New builds a Reg from tools. Entries with an empty name or
// nil handler are skipped; later entries replace earlier ones with the
// same name.
func New(tools ...Tool) *Reg {
	r := &Reg{handlers: make(map[string]Handler, len(tools))}
	for _, t := range tools {
		if t.Name == "" || t.Handler == nil {
			continue
		}
		r.handlers[t.Name] = t.Handler
	}

	return r
}

// Dispatch runs the handler registered for name with args. It returns an
// error when no handler is registered (including on a nil Reg).
func (r *Reg) Dispatch(name string, args map[string]any) (map[string]any, error) {
	if r == nil {
		return nil, fmt.Errorf("reg: unknown tool %q", name)
	}

	handler, ok := r.handlers[name]
	if !ok {
		return nil, fmt.Errorf("reg: unknown tool %q", name)
	}

	if args == nil {
		args = map[string]any{}
	}

	return handler(args)
}

// Names returns the registered tool names in sorted order.
func (r *Reg) Names() []string {
	if r == nil {
		return nil
	}

	names := make([]string, 0, len(r.handlers))
	for name := range r.handlers {
		names = append(names, name)
	}
	sort.Strings(names)

	return names
}
