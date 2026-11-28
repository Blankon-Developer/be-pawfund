package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/Blankon-Developer/be-pawfund/internal/repository"
	"github.com/google/uuid"
)

// ChainLogDecoder turns raw logs into Pawfund campaign events. ok=false means the log is not a
// campaign event this service handles.
type ChainLogDecoder interface {
	Decode(log domain.ChainLog) (event domain.CampaignChainEvent, ok bool, err error)
}

// ChainEventRepository applies one decoded campaign event.
type ChainEventRepository interface {
	ApplyCampaignEvent(
		ctx context.Context,
		eventID uuid.UUID,
		recordID uuid.UUID,
		event domain.CampaignChainEvent,
	) (repository.ChainEventOutcome, error)
}

// ChainEventSummary counts what happened to each log in a batch.
type ChainEventSummary struct {
	Received        int `json:"received"`
	Applied         int `json:"applied"`
	Duplicates      int `json:"duplicates"`
	UnknownCampaign int `json:"unknownCampaign"`
	Ignored         int `json:"ignored"`
	Invalid         int `json:"invalid"`
	Failed          int `json:"failed"`
}

// ChainEventService applies Pawfund logs from webhooks and backfills.
type ChainEventService struct {
	decoder    ChainLogDecoder
	repository ChainEventRepository
	newID      IDGenerator
	logger     *slog.Logger
}

func NewChainEventService(
	decoder ChainLogDecoder,
	repository ChainEventRepository,
	newID IDGenerator,
	logger *slog.Logger,
) *ChainEventService {
	if newID == nil {
		newID = uuid.NewV7
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ChainEventService{
		decoder:    decoder,
		repository: repository,
		newID:      newID,
		logger:     logger,
	}
}

// ApplyLogs applies logs in chain order, each in its own transaction, and keeps going after a
// failure. Logs from other contracts or with unknown topics are ignored, and campaign logs that do
// not match the ABI are logged and skipped because a retry cannot fix them. The returned error
// joins the failures that a retry may fix; logs applied before it are deduplicated on the retry.
func (s *ChainEventService) ApplyLogs(ctx context.Context, logs []domain.ChainLog) (ChainEventSummary, error) {
	if s == nil || s.decoder == nil || s.repository == nil {
		return ChainEventSummary{}, fmt.Errorf("service: apply chain logs: service is not configured")
	}

	ordered := slices.Clone(logs)
	slices.SortStableFunc(ordered, func(a, b domain.ChainLog) int {
		return cmp.Or(cmp.Compare(a.BlockNumber, b.BlockNumber), cmp.Compare(a.LogIndex, b.LogIndex))
	})

	summary := ChainEventSummary{Received: len(ordered)}
	var failures []error
	for _, log := range ordered {
		if err := ctx.Err(); err != nil {
			return summary, errors.Join(append(failures, err)...)
		}

		event, ok, err := s.decoder.Decode(log)
		if err != nil {
			summary.Invalid++
			s.logger.Error(
				"skipping malformed pawfund log",
				"txHash", log.TxHash,
				"logIndex", log.LogIndex,
				"blockNumber", log.BlockNumber,
				"error", err,
			)
			continue
		}
		if !ok {
			summary.Ignored++
			continue
		}

		outcome, err := s.apply(ctx, event)
		if err != nil {
			summary.Failed++
			failures = append(failures, err)
			s.logger.Warn(
				"pawfund log not applied",
				"type", event.Type,
				"campaignId", event.CampaignID,
				"txHash", event.TxHash,
				"logIndex", event.LogIndex,
				"error", err,
			)
			continue
		}

		switch outcome {
		case repository.ChainEventApplied:
			summary.Applied++
			s.logger.Info(
				"pawfund log applied",
				"type", event.Type,
				"campaignId", event.CampaignID,
				"txHash", event.TxHash,
				"logIndex", event.LogIndex,
			)
		case repository.ChainEventDuplicate:
			summary.Duplicates++
		case repository.ChainEventUnknownCampaign:
			summary.UnknownCampaign++
			s.logger.Warn(
				"pawfund log references unknown campaign",
				"type", event.Type,
				"campaignId", event.CampaignID,
				"txHash", event.TxHash,
				"logIndex", event.LogIndex,
			)
		default:
			summary.Failed++
			failures = append(failures, fmt.Errorf("service: apply chain log %s/%d: unexpected outcome %q",
				event.TxHash, event.LogIndex, outcome))
		}
	}
	return summary, errors.Join(failures...)
}

func (s *ChainEventService) apply(
	ctx context.Context,
	event domain.CampaignChainEvent,
) (repository.ChainEventOutcome, error) {
	eventID, err := s.newID()
	if err != nil {
		return "", fmt.Errorf("service: generate chain event id: %w", err)
	}
	recordID, err := s.newID()
	if err != nil {
		return "", fmt.Errorf("service: generate chain record id: %w", err)
	}
	outcome, err := s.repository.ApplyCampaignEvent(ctx, eventID, recordID, event)
	if err != nil {
		return "", fmt.Errorf("service: apply %s log %s/%d: %w", event.Type, event.TxHash, event.LogIndex, err)
	}
	return outcome, nil
}
