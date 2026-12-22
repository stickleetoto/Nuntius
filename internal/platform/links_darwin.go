package platform

import (
	"context"

	"nuntius/internal/core/model"
)

func nativeLinkKinds(ctx context.Context, _ []model.NetworkInterface) map[string]model.LinkKind {
	out, ok := inspectCommand(ctx, "networksetup", "-listallhardwareports")
	if !ok {
		return nil
	}
	return hardwarePortKinds(out)
}
