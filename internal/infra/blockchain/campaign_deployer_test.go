package blockchain

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestStubCampaignDeployerDeterministicResult(t *testing.T) {
	campaignID := uuid.MustParse("0198a123-4567-7abc-8123-456789abcdef")
	deployer := NewStubCampaignDeployer("")

	first, err := deployer.DeployCampaign(context.Background(), CampaignDeploymentParams{
		CampaignID: campaignID,
	})
	if err != nil {
		t.Fatalf("DeployCampaign() error = %v", err)
	}
	second, err := deployer.DeployCampaign(context.Background(), CampaignDeploymentParams{
		CampaignID: campaignID,
	})
	if err != nil {
		t.Fatalf("DeployCampaign() replay error = %v", err)
	}
	if first.ContractAddress != second.ContractAddress || first.TxHash != second.TxHash {
		t.Fatalf("results = %#v vs %#v", first, second)
	}
	if first.ContractAddress != StubContractAddress || first.TxHash == "" {
		t.Fatalf("deployment result = %#v", first)
	}
}

func TestStubCampaignDeployerUsesConfiguredPawfundAddress(t *testing.T) {
	const pawfund = "0x64bD5192cB735CB25C082Db33730691E428fb9AB"
	deployer := NewStubCampaignDeployer(pawfund)

	for _, raw := range []string{"0198a123-4567-7abc-8123-456789abcdef", "0198a123-4567-7abc-8123-456789abcde0"} {
		result, err := deployer.DeployCampaign(context.Background(), CampaignDeploymentParams{
			CampaignID: uuid.MustParse(raw),
		})
		if err != nil {
			t.Fatalf("DeployCampaign() error = %v", err)
		}
		if result.ContractAddress != pawfund {
			t.Fatalf("ContractAddress = %q, want shared Pawfund address %q", result.ContractAddress, pawfund)
		}
	}
}
