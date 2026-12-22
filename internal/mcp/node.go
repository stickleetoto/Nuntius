package mcp

import (
	"context"
	"errors"
	"fmt"

	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
)

// argumentError marks invalid tool input, which MCP reports as a protocol error.
type argumentError struct{ error }

// callNodeTool only reads local files. References are looked up in the registry
// and never used as paths.
func (s *Server) callNodeTool(ctx context.Context, name string, args map[string]any) (any, error) {
	switch name {
	case "nuntius_nodes":
		if err := onlyArguments(args); err != nil {
			return nil, err
		}
		nodes, err := s.deps.Nodes.List(ctx)
		return map[string]any{"nodes": nodes}, err
	case "nuntius_node_observation":
		if err := onlyArguments(args, "node"); err != nil {
			return nil, err
		}
		ref, err := stringArg(args, "node")
		if err != nil {
			return nil, argumentError{err}
		}
		node, latest, err := s.deps.Nodes.Latest(ctx, ref)
		return withSkipped(map[string]any{"node": node, "observation": latest}, err)
	case "nuntius_node_comparisons":
		if err := onlyArguments(args, "limit"); err != nil {
			return nil, err
		}
		limit, err := optionalIntArg(args, "limit", service.DefaultHistoryLimit)
		if err == nil && (limit < 1 || limit > service.MaxHistoryLimit) {
			err = fmt.Errorf("limit must be between 1 and %d", service.MaxHistoryLimit)
		}
		if err != nil {
			return nil, argumentError{err}
		}
		saved, err := s.deps.Comparisons.Recent(ctx, limit)
		return withSkipped(map[string]any{"comparisons": saved}, err)
	}
	return nil, argumentError{errors.New("unknown node tool")}
}

// withSkipped names damaged entries by ID. Their paths stay local.
func withSkipped(result map[string]any, err error) (any, error) {
	if damaged, ok := err.(*port.DamagedError); ok {
		result["skipped_damaged"] = damaged.IDs()
		return result, nil
	}
	return result, err
}

func onlyArguments(args map[string]any, allowed ...string) error {
next:
	for key := range args {
		for _, name := range allowed {
			if key == name {
				continue next
			}
		}
		return argumentError{fmt.Errorf("unknown argument %q", key)}
	}
	return nil
}

func nodeToolDefinitions() []map[string]any {
	return []map[string]any{
		{"name": "nuntius_nodes", "description": "List registered devices with their group, platform and last stored observation time.", "inputSchema": objectSchema(map[string]any{}, nil)},
		{"name": "nuntius_node_observation", "description": "Read the newest stored observation of one registered device. Addresses and host names are omitted.", "inputSchema": objectSchema(map[string]any{
			"node": map[string]any{"type": "string", "description": "Registered device name or ID"},
		}, []string{"node"})},
		{"name": "nuntius_node_comparisons", "description": "Read saved comparisons between devices, newest first. This does not run a comparison.", "inputSchema": objectSchema(map[string]any{
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": service.MaxHistoryLimit, "default": service.DefaultHistoryLimit},
		}, nil)},
	}
}
