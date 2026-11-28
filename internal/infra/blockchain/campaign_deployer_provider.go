package blockchain

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// DeploymentModeStub simulates campaign registration without RPC.
const DeploymentModeStub = "stub"

// DeploymentModeLive submits Pawfund.createCampaign transactions on-chain.
const DeploymentModeLive = "live"

// ConfiguredCampaignDeployer bundles the selected deployer and optional cleanup.
type ConfiguredCampaignDeployer struct {
	Deployer CampaignDeployer
	Close    func() error
}

// NewConfiguredCampaignDeployer selects stub or live Pawfund campaign registration.
func NewConfiguredCampaignDeployer(
	ctx context.Context,
	mode string,
	chainID int,
	rpcURL string,
	pawfundAddress string,
	privateKey string,
	confirmTimeout time.Duration,
) (ConfiguredCampaignDeployer, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", DeploymentModeStub:
		return ConfiguredCampaignDeployer{
			Deployer: NewStubCampaignDeployer(pawfundAddress),
			Close:    func() error { return nil },
		}, nil
	case DeploymentModeLive:
		pawfundDeployer, err := NewPawfundCampaignDeployer(ctx, PawfundCampaignDeployerConfig{
			RPCURL:         rpcURL,
			PawfundAddress: pawfundAddress,
			PrivateKey:     privateKey,
			ChainID:        chainID,
			ConfirmTimeout: confirmTimeout,
		})
		if err != nil {
			return ConfiguredCampaignDeployer{}, err
		}
		return ConfiguredCampaignDeployer{
			Deployer: pawfundDeployer,
			Close:    pawfundDeployer.Close,
		}, nil
	default:
		return ConfiguredCampaignDeployer{}, fmt.Errorf(
			"blockchain: campaign deployer: deployment mode %q is not supported",
			mode,
		)
	}
}
