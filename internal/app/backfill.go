package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/Blankon-Developer/be-pawfund/internal/config"
	"github.com/Blankon-Developer/be-pawfund/internal/infra/blockchain"
	"github.com/Blankon-Developer/be-pawfund/internal/infra/database"
	"github.com/Blankon-Developer/be-pawfund/internal/service"
	"github.com/google/uuid"
)

// RunBackfill replays Pawfund logs from cfg.StartBlock through the same chain event service the
// Alchemy webhook uses, then closes its database and RPC connections.
func RunBackfill(ctx context.Context, cfg config.BackfillConfig, logger *slog.Logger) (summary service.ChainEventSummary, err error) {
	if logger == nil {
		logger = slog.Default()
	}

	db, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return service.ChainEventSummary{}, fmt.Errorf("app: backfill database: %w", err)
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("app: close backfill database: %w", closeErr))
		}
	}()

	decoder, err := blockchain.NewPawfundEventDecoder(cfg.PawfundAddress)
	if err != nil {
		return service.ChainEventSummary{}, fmt.Errorf("app: backfill decoder: %w", err)
	}
	source, err := blockchain.NewPawfundLogSource(ctx, cfg.ChainRPCURL, cfg.PawfundAddress)
	if err != nil {
		return service.ChainEventSummary{}, fmt.Errorf("app: backfill log source: %w", err)
	}
	defer source.Close()

	chainEvents := service.NewChainEventService(
		decoder,
		database.NewPostgresChainEventRepository(db),
		uuid.NewV7,
		logger,
	)
	return service.NewChainBackfill(source, chainEvents, logger).Run(ctx, service.ChainBackfillRange{
		StartBlock: cfg.StartBlock,
		ToBlock:    cfg.ToBlock,
		BlockRange: cfg.BlockRange,
	})
}
