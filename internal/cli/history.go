package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"nuntius/internal/core/service"
)

func (a *App) runHistory(ctx context.Context, args []string, jsonMode bool) error {
	limit := service.DefaultHistoryLimit
	if len(args) > 0 {
		var raw string
		switch {
		case len(args) == 2 && args[0] == "--limit":
			raw = args[1]
		case len(args) == 1 && strings.HasPrefix(args[0], "--limit="):
			raw = strings.TrimPrefix(args[0], "--limit=")
		default:
			return errors.New("usage: nuntius history [--limit 10] [--json]")
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return errors.New("--limit requires an integer")
		}
		limit = n
	}
	batches, err := a.watch.Recent(ctx, limit)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(batches, true)
	}
	if len(batches) == 0 {
		fmt.Fprintln(a.out, "No recorded changes. Start with nuntius watch --record.")
	}
	for _, b := range batches {
		fmt.Fprintln(a.out, b.ObservedAt.Local().Format(time.RFC3339))
		if err := a.printWatchBatch(b, false); err != nil {
			return err
		}
	}
	return nil
}
