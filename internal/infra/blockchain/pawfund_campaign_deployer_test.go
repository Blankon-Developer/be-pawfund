package blockchain

import (
	"bytes"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/google/uuid"
)

func TestParsePawfundABI(t *testing.T) {
	parsed, err := ParsePawfundABI()
	if err != nil {
		t.Fatalf("ParsePawfundABI() error = %v", err)
	}
	method, ok := parsed.Methods[pawfundCreateCampaignMethod]
	if !ok {
		t.Fatalf("missing method %q", pawfundCreateCampaignMethod)
	}
	if got := method.Sig; got != "createCampaign(bytes16,address,uint256,uint256)" {
		t.Fatalf("createCampaign signature = %q", got)
	}
	for _, name := range []string{
		pawfundCampaignCreatedEvent,
		pawfundDonationReceivedEvent,
		pawfundWithdrawalEvent,
		pawfundCampaignCancelledEvent,
		pawfundRefundClaimedEvent,
	} {
		if _, ok := parsed.Events[name]; !ok {
			t.Fatalf("missing event %q", name)
		}
	}
}

func TestPackCreateCampaign(t *testing.T) {
	parsed, err := ParsePawfundABI()
	if err != nil {
		t.Fatalf("ParsePawfundABI() error = %v", err)
	}

	campaignID := uuid.MustParse("550e8400-e29b-41d4-a716-446655440000")
	fundraiser := "0x00000000000000000000000000000000000000f1"
	endAt := time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC)
	params := CampaignDeploymentParams{
		CampaignID:       campaignID,
		FundraiserWallet: fundraiser,
		GoalAmount:       10_000_000_000,
		EndAt:            endAt,
	}

	calldata, err := packCreateCampaign(parsed, params)
	if err != nil {
		t.Fatalf("packCreateCampaign() error = %v", err)
	}
	method := parsed.Methods[pawfundCreateCampaignMethod]
	if !bytes.Equal(calldata[:4], method.ID) {
		t.Fatalf("selector = %x, want %x", calldata[:4], method.ID)
	}
	args, err := method.Inputs.Unpack(calldata[4:])
	if err != nil {
		t.Fatalf("unpack calldata: %v", err)
	}
	if got := args[0].([16]byte); got != uuidToBytes16(campaignID) {
		t.Fatalf("campaignId = %x", got)
	}
	if got := args[1].(common.Address); got != common.HexToAddress(fundraiser) {
		t.Fatalf("fundraiser = %s", got.Hex())
	}
	if got := args[2].(*big.Int); got.Int64() != params.GoalAmount {
		t.Fatalf("goalAmount = %s", got)
	}
	if got := args[3].(*big.Int); got.Int64() != endAt.Unix() {
		t.Fatalf("endAt = %s", got)
	}

	invalid := []struct {
		name   string
		mutate func(*CampaignDeploymentParams)
		want   string
	}{
		{"nil campaign id", func(p *CampaignDeploymentParams) { p.CampaignID = uuid.Nil }, "campaign id is required"},
		{"zero goal", func(p *CampaignDeploymentParams) { p.GoalAmount = 0 }, "goal amount must be positive"},
		{"invalid wallet", func(p *CampaignDeploymentParams) { p.FundraiserWallet = "0xFundraiser" }, "fundraiser wallet is invalid"},
		{"zero wallet", func(p *CampaignDeploymentParams) { p.FundraiserWallet = common.Address{}.Hex() }, "fundraiser wallet is required"},
		{"missing end", func(p *CampaignDeploymentParams) { p.EndAt = time.Time{} }, "end time is required"},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			p := params
			tt.mutate(&p)
			if _, err := packCreateCampaign(parsed, p); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("packCreateCampaign() error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestFindCampaignCreatedLog(t *testing.T) {
	parsed, err := ParsePawfundABI()
	if err != nil {
		t.Fatalf("ParsePawfundABI() error = %v", err)
	}

	pawfund := common.HexToAddress("0x64bD5192cB735CB25C082Db33730691E428fb9AB")
	other := common.HexToAddress("0x00000000000000000000000000000000000000c1")
	campaignID := uuid.MustParse("550e8400-e29b-41d4-a716-446655440000")
	otherCampaignID := uuid.MustParse("0198a123-4567-7abc-8123-456789abcdef")
	eventID := parsed.Events[pawfundCampaignCreatedEvent].ID
	fundraiserTopic := common.BytesToHash(common.HexToAddress("0x00000000000000000000000000000000000000f1").Bytes())

	topic := campaignIDTopic(campaignID)
	if got := topic.Hex(); got != "0x550e8400e29b41d4a716446655440000"+strings.Repeat("0", 32) {
		t.Fatalf("campaign id topic = %s, want left-aligned bytes16", got)
	}

	logs := []*types.Log{
		{Address: other, Index: 1, Topics: []common.Hash{eventID, topic, fundraiserTopic}},
		{Address: pawfund, Index: 2, Topics: []common.Hash{eventID, campaignIDTopic(otherCampaignID), fundraiserTopic}},
		{Address: pawfund, Index: 3, Topics: []common.Hash{parsed.Events[pawfundDonationReceivedEvent].ID, topic, fundraiserTopic}},
		{Address: pawfund, Index: 4, Topics: []common.Hash{eventID, topic, fundraiserTopic}},
	}

	logIndex, err := findCampaignCreatedLog(parsed, pawfund, campaignID, logs)
	if err != nil {
		t.Fatalf("findCampaignCreatedLog() error = %v", err)
	}
	if logIndex != 4 {
		t.Fatalf("log index = %d, want 4", logIndex)
	}

	if _, err := findCampaignCreatedLog(parsed, pawfund, campaignID, logs[:3]); err == nil {
		t.Fatal("findCampaignCreatedLog() error = nil, want not found")
	}
}
