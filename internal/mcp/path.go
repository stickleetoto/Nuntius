package mcp

import (
	"errors"

	"nuntius/internal/core/service"
)

var familySchema = map[string]any{"type": "string", "enum": []string{"ipv4", "ipv6"}, "description": "Address family. The call fails when the target has no address in it"}

func (s *Server) pathFor(args map[string]any) (service.PathService, error) {
	path := s.deps.Path
	text, ok := args["family"].(string)
	if !ok && args["family"] != nil {
		return path, errors.New("argument \"family\" must be ipv4 or ipv6")
	}
	var err error
	path.Family, err = service.ParseFamily(text)
	return path, err
}
