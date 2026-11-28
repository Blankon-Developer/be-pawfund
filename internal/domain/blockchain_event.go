package domain

import (
	"time"

	"github.com/google/uuid"
)

type BlockchainEventType string

const (
	BlockchainEventTypeCampaignCreated   BlockchainEventType = "campaign_created"
	BlockchainEventTypeDonationCreated   BlockchainEventType = "donation_created"
	BlockchainEventTypeWithdrawal        BlockchainEventType = "withdrawal"
	BlockchainEventTypeCampaignCancelled BlockchainEventType = "campaign_cancelled"
	BlockchainEventTypeRefundClaimed     BlockchainEventType = "refund_claimed"
)

// BlockchainEvent records an on-chain log the application has observed.
type BlockchainEvent struct {
	ID          uuid.UUID
	TxHash      string
	LogIndex    int
	Type        BlockchainEventType
	BlockNumber int
	CreatedAt   time.Time
}

// ChainLog is a raw EVM log, still hex encoded, as delivered by a webhook or eth_getLogs.
// LogIndex is the log's position within its block.
type ChainLog struct {
	Address     string
	Topics      []string
	Data        string
	TxHash      string
	LogIndex    int
	BlockNumber int
	BlockTime   time.Time
}

// CampaignChainEvent is a decoded Pawfund campaign log. Account is the donor for donations and
// refunds and the fundraiser otherwise. Totals are the contract's running values after the event.
type CampaignChainEvent struct {
	Type            BlockchainEventType
	ContractAddress string
	CampaignID      uuid.UUID
	Account         string
	TxHash          string
	LogIndex        int
	BlockNumber     int
	BlockTime       time.Time

	// Amount is the donation, withdrawal, or refund amount in USDC base units.
	Amount int64
	// TotalDonated and DonorCount are set for donations.
	TotalDonated int64
	DonorCount   int64
	// TotalWithdrawn is set for withdrawals.
	TotalWithdrawn int64
	// TotalRefunded is set for refunds.
	TotalRefunded int64
	// GoalAmount and EndAt are set for campaign creation.
	GoalAmount int64
	EndAt      time.Time
	// RefundLiability and ShortfallFunded are set for cancellation.
	RefundLiability int64
	ShortfallFunded int64
}

// BlockchainEvent returns the event row stored for this log.
func (e CampaignChainEvent) BlockchainEvent(id uuid.UUID) BlockchainEvent {
	return BlockchainEvent{
		ID:          id,
		TxHash:      e.TxHash,
		LogIndex:    e.LogIndex,
		Type:        e.Type,
		BlockNumber: e.BlockNumber,
		CreatedAt:   e.BlockTime,
	}
}
