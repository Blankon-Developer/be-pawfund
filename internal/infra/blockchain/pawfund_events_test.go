package blockchain

import (
	"math"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/google/uuid"
)

const (
	testPawfundAddress = "0x64bD5192cB735CB25C082Db33730691E428fb9AB"
	testTxHash         = "0x9f1b6f0c2a4e3d5b7c8a9e0f1d2c3b4a5968778695a4b3c2d1e0f9a8b7c6d5e4"
	// Topics pinned by sc-pawfund-monolith test/PawfundEventLayout.t.sol and its README.
	topicCampaignCreated   = "0x54b88267d5ee35034d67f1aad6c59450c8b5bd1561c46240e9490c16b2abdc3f"
	topicDonationReceived  = "0xdcb3618989129c8f18bc80a0a28ac23c551b2f6e82f90956c59eb5c76d31411d"
	topicWithdrawal        = "0x9dd7b7e41e0c0752279bb9f9c4d8e5a04c96e5b0a4f60f5e863e7807ee05d011"
	topicCampaignCancelled = "0xf2931d898448f8f48e7e450acb59c4f8c58013253ab505df3173f30f3e298428"
	topicRefundClaimed     = "0xc76135f76b0035560d845ecaf893a6cc11859fbbb3539b267e351d6d615b12d7"
	topicTokenRecovered    = "0x879f92dded0f26b83c3e00b12e0395dc72cfc3077343d1854ed6988edd1f9096"
)

var (
	testCampaignID = uuid.MustParse("550e8400-e29b-41d4-a716-446655440000")
	// Left-aligned bytes16 campaignId topic, as in the README example.
	testCampaignTopic = "0x550e8400e29b41d4a716446655440000" + strings.Repeat("0", 32)
	testAccount       = common.HexToAddress("0x00000000000000000000000000000000000000f1")
	testAccountTopic  = "0x" + strings.Repeat("0", 24) + "00000000000000000000000000000000000000f1"
	testBlockTime     = time.Date(2026, 11, 29, 6, 0, 0, 0, time.UTC)
)

func TestPawfundEventTopicsMatchContractLayout(t *testing.T) {
	parsed, err := ParsePawfundABI()
	if err != nil {
		t.Fatalf("ParsePawfundABI() error = %v", err)
	}
	want := map[string]string{
		pawfundCampaignCreatedEvent:   topicCampaignCreated,
		pawfundDonationReceivedEvent:  topicDonationReceived,
		pawfundWithdrawalEvent:        topicWithdrawal,
		pawfundCampaignCancelledEvent: topicCampaignCancelled,
		pawfundRefundClaimedEvent:     topicRefundClaimed,
		"TokenRecovered":              topicTokenRecovered,
	}
	for name, topic := range want {
		if got := parsed.Events[name].ID.Hex(); got != topic {
			t.Errorf("%s topic0 = %s, want %s", name, got, topic)
		}
	}
}

func TestPawfundEventDecoderDecodesCampaignEvents(t *testing.T) {
	decoder := mustNewDecoder(t)

	tests := []struct {
		name  string
		topic string
		data  []int64
		want  domain.CampaignChainEvent
	}{
		{
			name:  "campaign created",
			topic: topicCampaignCreated,
			data:  []int64{10_000_000_000, 1_793_000_000},
			want: domain.CampaignChainEvent{
				Type:       domain.BlockchainEventTypeCampaignCreated,
				GoalAmount: 10_000_000_000,
				EndAt:      time.Unix(1_793_000_000, 0).UTC(),
			},
		},
		{
			name:  "donation received",
			topic: topicDonationReceived,
			data:  []int64{25_000_000, 125_000_000, 4},
			want: domain.CampaignChainEvent{
				Type:         domain.BlockchainEventTypeDonationCreated,
				Amount:       25_000_000,
				TotalDonated: 125_000_000,
				DonorCount:   4,
			},
		},
		{
			name:  "withdrawal",
			topic: topicWithdrawal,
			data:  []int64{10_000_000, 30_000_000},
			want: domain.CampaignChainEvent{
				Type:           domain.BlockchainEventTypeWithdrawal,
				Amount:         10_000_000,
				TotalWithdrawn: 30_000_000,
			},
		},
		{
			name:  "campaign cancelled",
			topic: topicCampaignCancelled,
			data:  []int64{95_000_000, 5_000_000},
			want: domain.CampaignChainEvent{
				Type:            domain.BlockchainEventTypeCampaignCancelled,
				RefundLiability: 95_000_000,
				ShortfallFunded: 5_000_000,
			},
		},
		{
			name:  "refund claimed",
			topic: topicRefundClaimed,
			data:  []int64{25_000_000, 40_000_000},
			want: domain.CampaignChainEvent{
				Type:          domain.BlockchainEventTypeRefundClaimed,
				Amount:        25_000_000,
				TotalRefunded: 40_000_000,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := campaignLog(tt.topic, testCampaignTopic, testAccountTopic, words(tt.data...))
			// Emitter and tx hash casing must not matter.
			log.Address = strings.ToLower(log.Address)
			log.TxHash = "0x" + strings.ToUpper(log.TxHash[2:])

			got, ok, err := decoder.Decode(log)
			if err != nil || !ok {
				t.Fatalf("Decode() = ok %v, err %v", ok, err)
			}

			want := tt.want
			want.ContractAddress = testPawfundAddress
			want.CampaignID = testCampaignID
			want.Account = testAccount.Hex()
			want.TxHash = testTxHash
			want.LogIndex = 7
			want.BlockNumber = 31_000_000
			want.BlockTime = testBlockTime
			if got != want {
				t.Fatalf("Decode() =\n%#v\nwant\n%#v", got, want)
			}
		})
	}
}

func TestPawfundEventDecoderIgnoresUnrelatedLogs(t *testing.T) {
	decoder := mustNewDecoder(t)

	otherAddress := campaignLog(topicDonationReceived, testCampaignTopic, testAccountTopic, words(1, 1, 1))
	otherAddress.Address = "0x00000000000000000000000000000000000000c1"

	tokenRecovered := campaignLog(topicTokenRecovered, testAccountTopic, testAccountTopic, words(1))
	roleGranted := campaignLog(
		"0x2f8788117e7eff1d82e926ec794901d17c78024a50270940304540a733656f0d",
		"0x"+strings.Repeat("0", 64),
		testAccountTopic,
		"0x",
	)
	roleGranted.Topics = append(roleGranted.Topics, testAccountTopic)
	anonymous := campaignLog(topicDonationReceived, testCampaignTopic, testAccountTopic, words(1, 1, 1))
	anonymous.Topics = nil

	for name, log := range map[string]domain.ChainLog{
		"another emitter":            otherAddress,
		"token recovered":            tokenRecovered,
		"access control role change": roleGranted,
		"no topics":                  anonymous,
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok, err := decoder.Decode(log); ok || err != nil {
				t.Fatalf("Decode() = ok %v, err %v; want ignored", ok, err)
			}
		})
	}
}

func TestPawfundEventDecoderRejectsMalformedCampaignLogs(t *testing.T) {
	decoder := mustNewDecoder(t)
	valid := func() domain.ChainLog {
		return campaignLog(topicDonationReceived, testCampaignTopic, testAccountTopic, words(25_000_000, 125_000_000, 4))
	}
	tooLarge := new(big.Int).Lsh(big.NewInt(1), 63)

	tests := []struct {
		name   string
		mutate func(*domain.ChainLog)
		want   string
	}{
		{"right-aligned campaign id", func(l *domain.ChainLog) {
			l.Topics[1] = "0x" + strings.Repeat("0", 32) + "550e8400e29b41d4a716446655440000"
		}, "not a left-aligned bytes16"},
		{"zero campaign id", func(l *domain.ChainLog) { l.Topics[1] = "0x" + strings.Repeat("0", 64) }, "campaignId is zero"},
		{"dirty address topic", func(l *domain.ChainLog) { l.Topics[2] = "0x" + strings.Repeat("f", 64) }, "not a right-aligned address"},
		{"missing indexed topic", func(l *domain.ChainLog) { l.Topics = l.Topics[:2] }, "expected 3 topics"},
		{"short topic", func(l *domain.ChainLog) { l.Topics[1] = "0x550e8400" }, "want 32"},
		{"short data", func(l *domain.ChainLog) { l.Data = words(1, 2) }, "expected 96 data bytes"},
		{"data without prefix", func(l *domain.ChainLog) { l.Data = strings.TrimPrefix(l.Data, "0x") }, "not 0x-prefixed hex"},
		{"amount beyond int64", func(l *domain.ChainLog) { l.Data = bigWords(tooLarge, big.NewInt(1), big.NewInt(1)) }, "exceeds the supported range"},
		{"donor count beyond int32", func(l *domain.ChainLog) { l.Data = words(1, 1, math.MaxInt32+1) }, "donorCount"},
		{"invalid emitter", func(l *domain.ChainLog) { l.Address = "pawfund" }, "emitter address"},
		{"invalid tx hash", func(l *domain.ChainLog) { l.TxHash = "0x1234" }, "tx hash"},
		{"zero block number", func(l *domain.ChainLog) { l.BlockNumber = 0 }, "block number must be positive"},
		{"missing block time", func(l *domain.ChainLog) { l.BlockTime = time.Time{} }, "block time is required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := valid()
			tt.mutate(&log)
			if _, ok, err := decoder.Decode(log); ok || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Decode() = ok %v, err %v; want error containing %q", ok, err, tt.want)
			}
		})
	}
}

func TestNewPawfundEventDecoderRejectsInvalidAddress(t *testing.T) {
	if _, err := NewPawfundEventDecoder("0x1234"); err == nil {
		t.Fatal("NewPawfundEventDecoder() error = nil, want invalid address")
	}
}

func mustNewDecoder(t *testing.T) *PawfundEventDecoder {
	t.Helper()
	decoder, err := NewPawfundEventDecoder(testPawfundAddress)
	if err != nil {
		t.Fatalf("NewPawfundEventDecoder() error = %v", err)
	}
	if decoder.Address() != testPawfundAddress {
		t.Fatalf("Address() = %q", decoder.Address())
	}
	return decoder
}

func campaignLog(topic0, topic1, topic2, data string) domain.ChainLog {
	return domain.ChainLog{
		Address:     testPawfundAddress,
		Topics:      []string{topic0, topic1, topic2},
		Data:        data,
		TxHash:      testTxHash,
		LogIndex:    7,
		BlockNumber: 31_000_000,
		BlockTime:   testBlockTime,
	}
}

func words(values ...int64) string {
	ints := make([]*big.Int, 0, len(values))
	for _, value := range values {
		ints = append(ints, big.NewInt(value))
	}
	return bigWords(ints...)
}

func bigWords(values ...*big.Int) string {
	var data []byte
	for _, value := range values {
		data = append(data, common.LeftPadBytes(value.Bytes(), 32)...)
	}
	return hexutil.Encode(data)
}
