package mcp

import (
	"context"
	"errors"
	"fmt"

	"nuntius/internal/core/service"
)

// callCheckTool reads saved traces and registered targets. Its only active tool
// runs a registered target by name; it cannot add targets or change their checks.
func (s *Server) callCheckTool(ctx context.Context, name string, args map[string]any) (any, error) {
	allowed := map[string][]string{"nuntius_check": {"target"}, "nuntius_traces": {"limit"}, "nuntius_saved_trace": {"trace"}, "nuntius_trace_diff": {"from", "to"}}
	if err := onlyArguments(args, allowed[name]...); err != nil {
		return nil, err
	}
	var text []string
	if name != "nuntius_traces" {
		for _, key := range allowed[name] {
			value, err := stringArg(args, key)
			if err != nil {
				return nil, argumentError{err}
			}
			text = append(text, value)
		}
	}
	switch name {
	case "nuntius_targets":
		targets, err := s.deps.Checks.Targets.List(ctx)
		return map[string]any{"targets": targets}, err
	case "nuntius_check":
		return s.deps.Checks.Run(ctx, text[0])
	case "nuntius_traces":
		limit, err := optionalIntArg(args, "limit", service.DefaultHistoryLimit)
		if err == nil && (limit < 1 || limit > service.MaxHistoryLimit) {
			err = fmt.Errorf("limit must be between 1 and %d", service.MaxHistoryLimit)
		}
		if err != nil {
			return nil, argumentError{err}
		}
		traces, err := s.deps.Traces.List(ctx, limit)
		return withSkipped(map[string]any{"traces": traces}, err)
	case "nuntius_saved_trace":
		return s.deps.Traces.Get(ctx, text[0])
	case "nuntius_trace_diff":
		return s.deps.Traces.Diff(ctx, text[0], text[1])
	}
	return nil, argumentError{errors.New("unknown check tool")}
}

func checkToolDefinitions() []map[string]any {
	trace := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	return []map[string]any{
		{"name": "nuntius_targets", "description": "List hosts the user approved for measurements, with the checks allowed for each.", "inputSchema": objectSchema(map[string]any{}, nil)},
		{"name": "nuntius_check", "description": "Run the allowed checks of one approved target. Accepts a registered target name only, not a host.", "inputSchema": objectSchema(map[string]any{
			"target": map[string]any{"type": "string", "description": "Registered target name"},
		}, []string{"target"})},
		{"name": "nuntius_traces", "description": "List saved traces, newest first, without their hops. This does not run a trace.", "inputSchema": objectSchema(map[string]any{
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": service.MaxHistoryLimit, "default": service.DefaultHistoryLimit},
		}, nil)},
		{"name": "nuntius_saved_trace", "description": "Read one saved trace with its hops.", "inputSchema": objectSchema(map[string]any{
			"trace": trace("Trace ID or name"),
		}, []string{"trace"})},
		{"name": "nuntius_trace_diff", "description": "Compare two saved traces. Hops that did not answer are listed separately and do not show a broken connection.", "inputSchema": objectSchema(map[string]any{
			"from": trace("Earlier trace ID or name"),
			"to":   trace("Later trace ID or name"),
		}, []string{"from", "to"})},
	}
}
