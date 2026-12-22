package port

import (
	"context"

	"nuntius/internal/core/model"
)

type EnvironmentProbe interface {
	InspectEnvironment(ctx context.Context, identifiers bool) (model.EnvironmentReport, error)
}
