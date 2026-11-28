package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/Blankon-Developer/be-pawfund/internal/repository"
	"github.com/google/uuid"
)

type PostgresChainEventRepository struct {
	db *sql.DB
}

func NewPostgresChainEventRepository(db *sql.DB) *PostgresChainEventRepository {
	return &PostgresChainEventRepository{db: db}
}

func (r *PostgresChainEventRepository) ApplyCampaignEvent(
	ctx context.Context,
	eventID uuid.UUID,
	recordID uuid.UUID,
	event domain.CampaignChainEvent,
) (repository.ChainEventOutcome, error) {
	if err := validateCampaignChainEvent(eventID, recordID, event); err != nil {
		return "", err
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("repository: begin apply chain event transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Locking the campaign serializes every log for it, including the deployer's
	// CompleteDeployment, so the position check below cannot race.
	const lockCampaign = `
		SELECT status, event_id IS NOT NULL
		FROM campaigns
		WHERE id = $1
		FOR UPDATE
	`
	var status domain.CampaignStatus
	var deployed bool
	if err := tx.QueryRowContext(ctx, lockCampaign, event.CampaignID).Scan(&status, &deployed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.ChainEventUnknownCampaign, nil
		}
		return "", fmt.Errorf("repository: lock campaign for chain event: %w", err)
	}

	const insertEvent = `
		INSERT INTO blockchain_events (id, tx_hash, log_index, type, block_number, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tx_hash, log_index) DO NOTHING
		RETURNING id
	`
	var insertedID uuid.UUID
	if err := tx.QueryRowContext(
		ctx,
		insertEvent,
		eventID,
		event.TxHash,
		event.LogIndex,
		string(event.Type),
		event.BlockNumber,
		event.BlockTime.UTC(),
	).Scan(&insertedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.ChainEventDuplicate, nil
		}
		return "", fmt.Errorf("repository: insert chain event: %w", err)
	}

	switch event.Type {
	case domain.BlockchainEventTypeCampaignCreated:
		err = activateCampaign(ctx, tx, status, deployed, eventID, event)
	case domain.BlockchainEventTypeDonationCreated:
		err = applyDonation(ctx, tx, eventID, recordID, event)
	case domain.BlockchainEventTypeWithdrawal:
		err = insertWithdrawal(ctx, tx, eventID, recordID, event)
	case domain.BlockchainEventTypeCampaignCancelled:
		err = cancelCampaign(ctx, tx, deployed, event)
	case domain.BlockchainEventTypeRefundClaimed:
		err = insertRefund(ctx, tx, eventID, recordID, event)
	}
	if err != nil {
		return "", err
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("repository: commit chain event: %w", err)
	}
	return repository.ChainEventApplied, nil
}

func validateCampaignChainEvent(eventID, recordID uuid.UUID, event domain.CampaignChainEvent) error {
	switch {
	case eventID == uuid.Nil:
		return fmt.Errorf("repository: apply chain event: event id is required")
	case event.CampaignID == uuid.Nil:
		return fmt.Errorf("repository: apply chain event: campaign id is required")
	case strings.TrimSpace(event.TxHash) == "":
		return fmt.Errorf("repository: apply chain event: tx hash is required")
	case event.BlockTime.IsZero():
		return fmt.Errorf("repository: apply chain event: block time is required")
	}

	switch event.Type {
	case domain.BlockchainEventTypeCampaignCreated:
		if strings.TrimSpace(event.ContractAddress) == "" {
			return fmt.Errorf("repository: apply chain event: contract address is required")
		}
	case domain.BlockchainEventTypeCampaignCancelled:
	case domain.BlockchainEventTypeDonationCreated,
		domain.BlockchainEventTypeWithdrawal,
		domain.BlockchainEventTypeRefundClaimed:
		if recordID == uuid.Nil {
			return fmt.Errorf("repository: apply chain event: record id is required for %s", event.Type)
		}
		if strings.TrimSpace(event.Account) == "" {
			return fmt.Errorf("repository: apply chain event: account is required for %s", event.Type)
		}
	default:
		return fmt.Errorf("repository: apply chain event: unsupported event type %q", event.Type)
	}
	return nil
}

// activateCampaign marks a campaign live when CampaignCreated is the first proof of its
// registration. A campaign the deployer already completed keeps its own event.
func activateCampaign(
	ctx context.Context,
	tx *sql.Tx,
	status domain.CampaignStatus,
	deployed bool,
	eventID uuid.UUID,
	event domain.CampaignChainEvent,
) error {
	if deployed || (status != domain.CampaignStatusPending && status != domain.CampaignStatusFailed) {
		return nil
	}
	const query = `
		UPDATE campaigns
		SET status = 'active', event_id = $2, contract_address = $3
		WHERE id = $1
	`
	if _, err := tx.ExecContext(ctx, query, event.CampaignID, eventID, event.ContractAddress); err != nil {
		return fmt.Errorf("repository: activate campaign from chain event: %w", err)
	}
	return nil
}

func applyDonation(
	ctx context.Context,
	tx *sql.Tx,
	eventID uuid.UUID,
	donationID uuid.UUID,
	event domain.CampaignChainEvent,
) error {
	const insertDonation = `
		INSERT INTO donations (id, campaign_id, supporter_id, donor_address, event_id, amount)
		VALUES (
			$1,
			$2,
			(
				SELECT u.id
				FROM users u
				JOIN supporters s ON s.id = u.id
				WHERE u.role = 'supporter'
					AND u.deleted_at IS NULL
					AND LOWER(u.wallet_address) = LOWER($3::text)
			),
			$3::text,
			$4,
			$5
		)
	`
	if _, err := tx.ExecContext(
		ctx,
		insertDonation,
		donationID,
		event.CampaignID,
		event.Account,
		eventID,
		event.Amount,
	); err != nil {
		return fmt.Errorf("repository: insert donation from chain event: %w", err)
	}

	const updateTotals = `
		UPDATE campaigns
		SET raised_amount = $2,
			donor_count = $3,
			raised_block_number = $4,
			raised_log_index = $5
		WHERE id = $1
			AND (
				raised_block_number IS NULL
				OR (raised_block_number, raised_log_index) < ($4::bigint, $5::integer)
			)
	`
	if _, err := tx.ExecContext(
		ctx,
		updateTotals,
		event.CampaignID,
		event.TotalDonated,
		event.DonorCount,
		event.BlockNumber,
		event.LogIndex,
	); err != nil {
		return fmt.Errorf("repository: update campaign totals from chain event: %w", err)
	}
	return nil
}

func insertWithdrawal(
	ctx context.Context,
	tx *sql.Tx,
	eventID uuid.UUID,
	withdrawalID uuid.UUID,
	event domain.CampaignChainEvent,
) error {
	const query = `
		INSERT INTO withdrawals (id, campaign_id, event_id, amount, created_at)
		VALUES ($1, $2, $3, $4, $5)
	`
	if _, err := tx.ExecContext(
		ctx,
		query,
		withdrawalID,
		event.CampaignID,
		eventID,
		event.Amount,
		event.BlockTime.UTC(),
	); err != nil {
		return fmt.Errorf("repository: insert withdrawal from chain event: %w", err)
	}
	return nil
}

// cancelCampaign needs the campaign's creation to be recorded first: a cancelled campaign must
// reference its CampaignCreated event.
func cancelCampaign(ctx context.Context, tx *sql.Tx, deployed bool, event domain.CampaignChainEvent) error {
	if !deployed {
		return fmt.Errorf("repository: cancel campaign %s: %w", event.CampaignID, repository.ErrCampaignNotDeployed)
	}
	const query = `
		UPDATE campaigns
		SET status = 'cancelled'
		WHERE id = $1
	`
	if _, err := tx.ExecContext(ctx, query, event.CampaignID); err != nil {
		return fmt.Errorf("repository: cancel campaign from chain event: %w", err)
	}
	return nil
}

func insertRefund(
	ctx context.Context,
	tx *sql.Tx,
	eventID uuid.UUID,
	refundID uuid.UUID,
	event domain.CampaignChainEvent,
) error {
	const query = `
		INSERT INTO refunds (id, campaign_id, donor_address, event_id, amount, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	if _, err := tx.ExecContext(
		ctx,
		query,
		refundID,
		event.CampaignID,
		event.Account,
		eventID,
		event.Amount,
		event.BlockTime.UTC(),
	); err != nil {
		return fmt.Errorf("repository: insert refund from chain event: %w", err)
	}
	return nil
}
