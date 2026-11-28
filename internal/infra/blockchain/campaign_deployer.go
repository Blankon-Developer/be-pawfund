package blockchain

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// CampaignDeploymentParams is the on-chain input for registering a campaign.
type CampaignDeploymentParams struct {
	CampaignID       uuid.UUID
	FundraiserID     uuid.UUID
	FundraiserWallet string
	GoalAmount       int64
	EndAt            time.Time
	ChainID          int
	Title            string
}

// CampaignDeploymentResult is the observed outcome of a successful registration.
// ContractAddress is the Pawfund contract that holds the campaign, shared by every campaign.
type CampaignDeploymentResult struct {
	ContractAddress string
	TxHash          string
	LogIndex        int
	BlockNumber     int
	EventCreatedAt  time.Time
}

// CampaignDeployer registers a campaign on-chain (Pawfund.createCampaign).
type CampaignDeployer interface {
	DeployCampaign(ctx context.Context, params CampaignDeploymentParams) (CampaignDeploymentResult, error)
}

// StubContractAddress is reported by the stub deployer when no Pawfund address is configured.
const StubContractAddress = "0x0000000000000000000000000000000000000000"

// StubCampaignDeployer simulates campaign registration for development and tests.
type StubCampaignDeployer struct {
	contractAddress string
}

// NewStubCampaignDeployer reports contractAddress (the configured Pawfund address) for every
// campaign, or StubContractAddress when it is empty.
func NewStubCampaignDeployer(contractAddress string) *StubCampaignDeployer {
	contractAddress = strings.TrimSpace(contractAddress)
	if contractAddress == "" {
		contractAddress = StubContractAddress
	}
	return &StubCampaignDeployer{contractAddress: contractAddress}
}

func (d *StubCampaignDeployer) DeployCampaign(
	ctx context.Context,
	params CampaignDeploymentParams,
) (CampaignDeploymentResult, error) {
	if d == nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: stub deploy campaign: deployer is required")
	}
	if err := ctx.Err(); err != nil {
		return CampaignDeploymentResult{}, err
	}
	if params.CampaignID == uuid.Nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: stub deploy campaign: campaign id is required")
	}

	return CampaignDeploymentResult{
		ContractAddress: d.contractAddress,
		TxHash:          stubTxHash(params.CampaignID),
		LogIndex:        0,
		BlockNumber:     1,
		EventCreatedAt:  time.Now().UTC(),
	}, nil
}

func stubTxHash(campaignID uuid.UUID) string {
	hex := strings.ReplaceAll(campaignID.String(), "-", "")
	if len(hex) > 64 {
		hex = hex[:64]
	}
	return "0x" + strings.Repeat("0", 64-len(hex)) + hex
}
