package mcp

import (
	"context"
	"errors"
)

// callHubTool reads stored hub state. No hub tool can change it or reach a device.
func (s *Server) callHubTool(ctx context.Context, name string, args map[string]any) (any, error) {
	if name != "nuntius_hub_nodes" {
		return nil, argumentError{errors.New("unknown hub tool")}
	}
	if err := onlyArguments(args); err != nil {
		return nil, err
	}
	if s.deps.HubNodes == nil {
		return nil, errors.New("this server has no hub")
	}
	nodes, err := s.deps.HubNodes(ctx)
	return map[string]any{"nodes": nodes}, err
}

func hubToolDefinitions() []map[string]any {
	return []map[string]any{
		{"name": "nuntius_hub_nodes", "description": "List devices enrolled at the hub on this machine with their connection state. The state is based on when the hub last received a report, not on a live check.", "inputSchema": objectSchema(map[string]any{}, nil)},
	}
}
