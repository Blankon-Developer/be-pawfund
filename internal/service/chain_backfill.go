package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
)

const (
	defaultBackfillFetchAttempts = 3
	defaultBackfillRetryDelay    = 2 * time.Second
)

// ChainLogSource reads contract logs by inclusive block range.
type ChainLogSource interface {
	LatestBlockNumber(ctx context.Context) (uint64, error)
	FetchLogs(ctx context.Context, fromBlock, toBlock uint64) ([]domain.ChainLog, error)
}

// ChainLogApplier applies a batch of raw logs.
type ChainLogApplier interface {
	ApplyLogs(ctx context.Context, logs []domain.ChainLog) (ChainEventSummary, error)
}

// ChainBackfillRange selects the blocks to scan. ToBlock zero means the chain head at start.
type ChainBackfillRange struct {
	StartBlock uint64
	ToBlock    uint64
	BlockRange uint64
}

// ChainBackfill replays historical Pawfund logs through the same applier as the webhook.
type ChainBackfill struct {
	source        ChainLogSource
	applier       ChainLogApplier
	logger        *slog.Logger
	fetchAttempts int
	retryDelay    time.Duration
}

func NewChainBackfill(source ChainLogSource, applier ChainLogApplier, logger *slog.Logger) *ChainBackfill {
	if logger == nil {
		logger = slog.Default()
	}
	return &ChainBackfill{
		source:        source,
		applier:       applier,
		logger:        logger,
		fetchAttempts: defaultBackfillFetchAttempts,
		retryDelay:    defaultBackfillRetryDelay,
	}
}

// Run fetches and applies logs one chunk of BlockRange blocks at a time. Applying is idempotent,
// so after a failure the backfill can be rerun from the block the error names.
func (b *ChainBackfill) Run(ctx context.Context, blocks ChainBackfillRange) (ChainEventSummary, error) {
	if b == nil || b.source == nil || b.applier == nil {
		return ChainEventSummary{}, fmt.Errorf("service: chain backfill: backfill is not configured")
	}
	if blocks.BlockRange == 0 {
		return ChainEventSummary{}, fmt.Errorf("service: chain backfill: block range must be positive")
	}

	toBlock := blocks.ToBlock
	if toBlock == 0 {
		head, err := b.source.LatestBlockNumber(ctx)
		if err != nil {
			return ChainEventSummary{}, fmt.Errorf("service: chain backfill: %w", err)
		}
		toBlock = head
	}
	if toBlock < blocks.StartBlock {
		return ChainEventSummary{}, fmt.Errorf(
			"service: chain backfill: start block %d is after end block %d", blocks.StartBlock, toBlock)
	}

	b.logger.Info(
		"pawfund backfill started",
		"fromBlock", blocks.StartBlock,
		"toBlock", toBlock,
		"blockRange", blocks.BlockRange,
	)
	var total ChainEventSummary
	for from := blocks.StartBlock; ; {
		end := toBlock
		if toBlock-from >= blocks.BlockRange {
			end = from + blocks.BlockRange - 1
		}

		logs, err := b.fetch(ctx, from, end)
		if err != nil {
			return total, fmt.Errorf("service: chain backfill blocks %d-%d (resume from block %d): %w", from, end, from, err)
		}
		summary, err := b.applier.ApplyLogs(ctx, logs)
		total = total.plus(summary)
		if err != nil {
			return total, fmt.Errorf("service: chain backfill blocks %d-%d (resume from block %d): %w", from, end, from, err)
		}
		if len(logs) > 0 {
			b.logger.Info(
				"pawfund backfill chunk applied",
				"fromBlock", from,
				"toBlock", end,
				"logs", summary.Received,
				"applied", summary.Applied,
				"duplicates", summary.Duplicates,
			)
		}

		if end == toBlock {
			break
		}
		from = end + 1
	}

	b.logger.Info(
		"pawfund backfill finished",
		"toBlock", toBlock,
		"logs", total.Received,
		"applied", total.Applied,
		"duplicates", total.Duplicates,
		"unknownCampaign", total.UnknownCampaign,
		"invalid", total.Invalid,
	)
	return total, nil
}

func (b *ChainBackfill) fetch(ctx context.Context, from, to uint64) ([]domain.ChainLog, error) {
	attempts := max(b.fetchAttempts, 1)
	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		var logs []domain.ChainLog
		logs, err = b.source.FetchLogs(ctx, from, to)
		if err == nil {
			return logs, nil
		}
		if attempt == attempts || ctx.Err() != nil {
			break
		}
		b.logger.Warn("pawfund backfill fetch failed; retrying", "fromBlock", from, "toBlock", to, "attempt", attempt, "error", err)
		timer := time.NewTimer(b.retryDelay * time.Duration(attempt))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, err
}

func (s ChainEventSummary) plus(other ChainEventSummary) ChainEventSummary {
	return ChainEventSummary{
		Received:        s.Received + other.Received,
		Applied:         s.Applied + other.Applied,
		Duplicates:      s.Duplicates + other.Duplicates,
		UnknownCampaign: s.UnknownCampaign + other.UnknownCampaign,
		Ignored:         s.Ignored + other.Ignored,
		Invalid:         s.Invalid + other.Invalid,
		Failed:          s.Failed + other.Failed,
	}
}
