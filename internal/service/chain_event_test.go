package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/Blankon-Developer/be-pawfund/internal/repository"
	"github.com/google/uuid"
)

// chainLogDecoderStub decodes a log by its first topic: "campaign" decodes, "malformed" fails,
// and anything else is ignored.
type chainLogDecoderStub struct{}

func (chainLogDecoderStub) Decode(log domain.ChainLog) (domain.CampaignChainEvent, bool, error) {
	switch log.Topics[0] {
	case "campaign":
		return domain.CampaignChainEvent{
			Type:        domain.BlockchainEventTypeDonationCreated,
			CampaignID:  uuid.MustParse(log.Data),
			TxHash:      log.TxHash,
			LogIndex:    log.LogIndex,
			BlockNumber: log.BlockNumber,
		}, true, nil
	case "malformed":
		return domain.CampaignChainEvent{}, false, errors.New("bad layout")
	default:
		return domain.CampaignChainEvent{}, false, nil
	}
}

type chainEventRepositoryStub struct {
	outcomes map[uuid.UUID]repository.ChainEventOutcome
	errs     map[uuid.UUID]error
	applied  []domain.CampaignChainEvent
	ids      []uuid.UUID
}

func (s *chainEventRepositoryStub) ApplyCampaignEvent(
	_ context.Context,
	eventID uuid.UUID,
	recordID uuid.UUID,
	event domain.CampaignChainEvent,
) (repository.ChainEventOutcome, error) {
	s.ids = append(s.ids, eventID, recordID)
	if err := s.errs[event.CampaignID]; err != nil {
		return "", err
	}
	s.applied = append(s.applied, event)
	if outcome, ok := s.outcomes[event.CampaignID]; ok {
		return outcome, nil
	}
	return repository.ChainEventApplied, nil
}

func TestChainEventServiceApplyLogsSummarizesOutcomes(t *testing.T) {
	applied := uuid.MustParse("0198a123-4567-7abc-8123-000000000001")
	duplicate := uuid.MustParse("0198a123-4567-7abc-8123-000000000002")
	unknown := uuid.MustParse("0198a123-4567-7abc-8123-000000000003")
	notDeployed := uuid.MustParse("0198a123-4567-7abc-8123-000000000004")

	store := &chainEventRepositoryStub{
		outcomes: map[uuid.UUID]repository.ChainEventOutcome{
			duplicate: repository.ChainEventDuplicate,
			unknown:   repository.ChainEventUnknownCampaign,
		},
		errs: map[uuid.UUID]error{notDeployed: repository.ErrCampaignNotDeployed},
	}
	service := newTestChainEventService(store)

	logs := []domain.ChainLog{
		chainLog("campaign", notDeployed, 10, 4),
		chainLog("campaign", unknown, 10, 3),
		chainLog("role", uuid.Nil, 10, 2),
		chainLog("malformed", uuid.Nil, 10, 1),
		chainLog("campaign", duplicate, 9, 9),
		chainLog("campaign", applied, 10, 0),
	}

	summary, err := service.ApplyLogs(context.Background(), logs)
	if !errors.Is(err, repository.ErrCampaignNotDeployed) {
		t.Fatalf("ApplyLogs() error = %v, want ErrCampaignNotDeployed", err)
	}
	want := ChainEventSummary{
		Received:        6,
		Applied:         1,
		Duplicates:      1,
		UnknownCampaign: 1,
		Ignored:         1,
		Invalid:         1,
		Failed:          1,
	}
	if summary != want {
		t.Fatalf("summary = %+v, want %+v", summary, want)
	}

	// Logs are applied in chain order even when delivered out of order.
	var order []uuid.UUID
	for _, event := range store.applied {
		order = append(order, event.CampaignID)
	}
	wantOrder := []uuid.UUID{duplicate, applied, unknown}
	if len(order) != len(wantOrder) {
		t.Fatalf("applied order = %v, want %v", order, wantOrder)
	}
	for i := range wantOrder {
		if order[i] != wantOrder[i] {
			t.Fatalf("applied order = %v, want %v", order, wantOrder)
		}
	}
	if logs[0].BlockNumber != 10 || logs[0].LogIndex != 4 {
		t.Fatal("ApplyLogs() reordered the caller's slice")
	}

	seen := map[uuid.UUID]bool{}
	for _, id := range store.ids {
		if id == uuid.Nil || seen[id] {
			t.Fatalf("generated ids %v are not unique and non-nil", store.ids)
		}
		seen[id] = true
	}
}

func TestChainEventServiceApplyLogsReportsIDGenerationFailure(t *testing.T) {
	store := &chainEventRepositoryStub{}
	service := NewChainEventService(
		chainLogDecoderStub{},
		store,
		func() (uuid.UUID, error) { return uuid.Nil, errors.New("entropy exhausted") },
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)

	summary, err := service.ApplyLogs(context.Background(), []domain.ChainLog{
		chainLog("campaign", uuid.MustParse("0198a123-4567-7abc-8123-000000000001"), 1, 0),
	})
	if err == nil || !strings.Contains(err.Error(), "entropy exhausted") {
		t.Fatalf("ApplyLogs() error = %v, want id generation failure", err)
	}
	if summary.Failed != 1 || len(store.applied) != 0 {
		t.Fatalf("summary = %+v, applied = %d", summary, len(store.applied))
	}
}

func TestChainEventServiceApplyLogsStopsWhenContextEnds(t *testing.T) {
	store := &chainEventRepositoryStub{}
	service := newTestChainEventService(store)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := service.ApplyLogs(ctx, []domain.ChainLog{
		chainLog("campaign", uuid.MustParse("0198a123-4567-7abc-8123-000000000001"), 1, 0),
	})
	if !errors.Is(err, context.Canceled) || len(store.applied) != 0 {
		t.Fatalf("ApplyLogs() error = %v, applied = %d", err, len(store.applied))
	}
}

func TestChainEventServiceApplyLogsRequiresDependencies(t *testing.T) {
	if _, err := NewChainEventService(nil, nil, nil, nil).ApplyLogs(context.Background(), nil); err == nil {
		t.Fatal("ApplyLogs() error = nil, want configuration error")
	}
}

func newTestChainEventService(store ChainEventRepository) *ChainEventService {
	return NewChainEventService(
		chainLogDecoderStub{},
		store,
		nil,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
}

func chainLog(topic string, campaignID uuid.UUID, blockNumber, logIndex int) domain.ChainLog {
	return domain.ChainLog{
		Topics:      []string{topic},
		Data:        campaignID.String(),
		TxHash:      "0xabc",
		LogIndex:    logIndex,
		BlockNumber: blockNumber,
	}
}
