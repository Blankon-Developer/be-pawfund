package repository

import (
	"context"
	"errors"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/google/uuid"
)

// ErrCampaignNotDeployed means a log needs the campaign's creation to be recorded first, for example
// a cancellation that arrives before CampaignCreated. The caller should retry the log later.
var ErrCampaignNotDeployed = errors.New("campaign deployment is not recorded yet")

// ChainEventOutcome says what applying one decoded log did.
type ChainEventOutcome string

const (
	// ChainEventApplied means the log was stored together with its effect on the campaign.
	ChainEventApplied ChainEventOutcome = "applied"
	// ChainEventDuplicate means a log with the same tx hash and log index was already stored.
	ChainEventDuplicate ChainEventOutcome = "duplicate"
	// ChainEventUnknownCampaign means no campaign has the log's campaignId, so nothing was stored.
	ChainEventUnknownCampaign ChainEventOutcome = "unknown_campaign"
)

type ChainEventRepository interface {
	// ApplyCampaignEvent stores the log as a blockchain event and applies it to its campaign in one
	// transaction. eventID is the new blockchain_events id, and recordID the id of the donation,
	// withdrawal, or refund row the log creates. Campaign totals only move forward: a log older
	// than the one they came from (by block number, then log index) leaves them untouched.
	ApplyCampaignEvent(
		ctx context.Context,
		eventID uuid.UUID,
		recordID uuid.UUID,
		event domain.CampaignChainEvent,
	) (ChainEventOutcome, error)
}
