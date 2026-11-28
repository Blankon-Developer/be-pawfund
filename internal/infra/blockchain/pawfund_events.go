package blockchain

import (
	"bytes"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/google/uuid"
)

// pawfundCampaignEventTypes maps the decoded Pawfund events to stored event types.
var pawfundCampaignEventTypes = map[string]domain.BlockchainEventType{
	pawfundCampaignCreatedEvent:   domain.BlockchainEventTypeCampaignCreated,
	pawfundDonationReceivedEvent:  domain.BlockchainEventTypeDonationCreated,
	pawfundWithdrawalEvent:        domain.BlockchainEventTypeWithdrawal,
	pawfundCampaignCancelledEvent: domain.BlockchainEventTypeCampaignCancelled,
	pawfundRefundClaimedEvent:     domain.BlockchainEventTypeRefundClaimed,
}

type pawfundEventSpec struct {
	eventType domain.BlockchainEventType
	event     abi.Event
}

// PawfundEventDecoder decodes campaign logs emitted by one Pawfund contract.
type PawfundEventDecoder struct {
	address common.Address
	events  map[common.Hash]pawfundEventSpec
}

func NewPawfundEventDecoder(pawfundAddress string) (*PawfundEventDecoder, error) {
	pawfundAddress = strings.TrimSpace(pawfundAddress)
	if !common.IsHexAddress(pawfundAddress) {
		return nil, fmt.Errorf("blockchain: pawfund event decoder: pawfund address is invalid")
	}
	parsed, err := ParsePawfundABI()
	if err != nil {
		return nil, err
	}

	events := make(map[common.Hash]pawfundEventSpec, len(pawfundCampaignEventTypes))
	for name, eventType := range pawfundCampaignEventTypes {
		event, ok := parsed.Events[name]
		if !ok {
			return nil, fmt.Errorf("blockchain: pawfund event decoder: event %q is not in abi", name)
		}
		events[event.ID] = pawfundEventSpec{eventType: eventType, event: event}
	}

	return &PawfundEventDecoder{
		address: common.HexToAddress(pawfundAddress),
		events:  events,
	}, nil
}

// Address is the Pawfund contract whose logs the decoder accepts.
func (d *PawfundEventDecoder) Address() string {
	return d.address.Hex()
}

// Decode returns ok=false without an error for logs emitted by another address or whose topic0 is
// not a campaign event (for example role, pause, or TokenRecovered events). A campaign log that
// does not match the ABI layout returns an error.
func (d *PawfundEventDecoder) Decode(log domain.ChainLog) (domain.CampaignChainEvent, bool, error) {
	if d == nil {
		return domain.CampaignChainEvent{}, false, fmt.Errorf("blockchain: decode pawfund log: decoder is required")
	}
	rawAddress := strings.TrimSpace(log.Address)
	if !common.IsHexAddress(rawAddress) {
		return domain.CampaignChainEvent{}, false, fmt.Errorf("blockchain: decode pawfund log: emitter address %q is invalid", log.Address)
	}
	if common.HexToAddress(rawAddress) != d.address || len(log.Topics) == 0 {
		return domain.CampaignChainEvent{}, false, nil
	}

	topics := make([]common.Hash, 0, len(log.Topics))
	for i, raw := range log.Topics {
		topic, err := parseHash(raw)
		if err != nil {
			return domain.CampaignChainEvent{}, false, fmt.Errorf("blockchain: decode pawfund log: topic %d: %w", i, err)
		}
		topics = append(topics, topic)
	}
	spec, ok := d.events[topics[0]]
	if !ok {
		return domain.CampaignChainEvent{}, false, nil
	}

	event, err := d.decodeCampaignEvent(spec, topics, log)
	if err != nil {
		return domain.CampaignChainEvent{}, false, fmt.Errorf("blockchain: decode pawfund %s log: %w", spec.event.Name, err)
	}
	return event, true, nil
}

func (d *PawfundEventDecoder) decodeCampaignEvent(
	spec pawfundEventSpec,
	topics []common.Hash,
	log domain.ChainLog,
) (domain.CampaignChainEvent, error) {
	if len(topics) != 3 {
		return domain.CampaignChainEvent{}, fmt.Errorf("expected 3 topics, got %d", len(topics))
	}
	campaignID, err := campaignIDFromTopic(topics[1])
	if err != nil {
		return domain.CampaignChainEvent{}, err
	}
	account, err := addressFromTopic(topics[2])
	if err != nil {
		return domain.CampaignChainEvent{}, err
	}
	txHash, err := parseHash(log.TxHash)
	if err != nil {
		return domain.CampaignChainEvent{}, fmt.Errorf("tx hash: %w", err)
	}
	if log.LogIndex < 0 {
		return domain.CampaignChainEvent{}, fmt.Errorf("log index must not be negative")
	}
	if log.BlockNumber <= 0 {
		return domain.CampaignChainEvent{}, fmt.Errorf("block number must be positive")
	}
	if log.BlockTime.IsZero() {
		return domain.CampaignChainEvent{}, fmt.Errorf("block time is required")
	}

	values, err := unpackUint256Data(spec.event, log.Data)
	if err != nil {
		return domain.CampaignChainEvent{}, err
	}

	event := domain.CampaignChainEvent{
		Type:            spec.eventType,
		ContractAddress: d.address.Hex(),
		CampaignID:      campaignID,
		Account:         account.Hex(),
		TxHash:          txHash.Hex(),
		LogIndex:        log.LogIndex,
		BlockNumber:     log.BlockNumber,
		BlockTime:       log.BlockTime.UTC(),
	}

	switch spec.eventType {
	case domain.BlockchainEventTypeCampaignCreated:
		event.GoalAmount = values[0]
		event.EndAt = time.Unix(values[1], 0).UTC()
	case domain.BlockchainEventTypeDonationCreated:
		event.Amount, event.TotalDonated, event.DonorCount = values[0], values[1], values[2]
		if event.DonorCount > math.MaxInt32 {
			return domain.CampaignChainEvent{}, fmt.Errorf("donorCount %d exceeds the supported range", event.DonorCount)
		}
	case domain.BlockchainEventTypeWithdrawal:
		event.Amount, event.TotalWithdrawn = values[0], values[1]
	case domain.BlockchainEventTypeCampaignCancelled:
		event.RefundLiability, event.ShortfallFunded = values[0], values[1]
	case domain.BlockchainEventTypeRefundClaimed:
		event.Amount, event.TotalRefunded = values[0], values[1]
	}
	return event, nil
}

// unpackUint256Data decodes the event's non-indexed uint256 words into int64 values.
func unpackUint256Data(event abi.Event, rawData string) ([]int64, error) {
	data, err := hexutil.Decode(strings.TrimSpace(rawData))
	if err != nil {
		return nil, fmt.Errorf("data is not 0x-prefixed hex: %w", err)
	}
	inputs := event.Inputs.NonIndexed()
	if len(data) != 32*len(inputs) {
		return nil, fmt.Errorf("expected %d data bytes, got %d", 32*len(inputs), len(data))
	}
	unpacked, err := inputs.Unpack(data)
	if err != nil {
		return nil, fmt.Errorf("unpack data: %w", err)
	}

	values := make([]int64, 0, len(unpacked))
	for i, raw := range unpacked {
		value, ok := raw.(*big.Int)
		if !ok {
			return nil, fmt.Errorf("%s is %T, want uint256", inputs[i].Name, raw)
		}
		if !value.IsInt64() {
			return nil, fmt.Errorf("%s %s exceeds the supported range", inputs[i].Name, value)
		}
		values = append(values, value.Int64())
	}
	return values, nil
}

// campaignIDFromTopic reads an indexed bytes16 campaignId, which is left-aligned in its topic.
func campaignIDFromTopic(topic common.Hash) (uuid.UUID, error) {
	if !bytes.Equal(topic[16:], make([]byte, 16)) {
		return uuid.Nil, fmt.Errorf("campaignId topic %s is not a left-aligned bytes16", topic.Hex())
	}
	id, err := uuid.FromBytes(topic[:16])
	if err != nil {
		return uuid.Nil, fmt.Errorf("campaignId topic: %w", err)
	}
	if id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("campaignId is zero")
	}
	return id, nil
}

// addressFromTopic reads an indexed address, which is right-aligned in its topic.
func addressFromTopic(topic common.Hash) (common.Address, error) {
	if !bytes.Equal(topic[:12], make([]byte, 12)) {
		return common.Address{}, fmt.Errorf("address topic %s is not a right-aligned address", topic.Hex())
	}
	return indexedAddressFromTopic(topic), nil
}

func parseHash(raw string) (common.Hash, error) {
	decoded, err := hexutil.Decode(strings.TrimSpace(raw))
	if err != nil {
		return common.Hash{}, fmt.Errorf("%q is not 0x-prefixed hex: %w", raw, err)
	}
	if len(decoded) != common.HashLength {
		return common.Hash{}, fmt.Errorf("%q is %d bytes, want %d", raw, len(decoded), common.HashLength)
	}
	return common.BytesToHash(decoded), nil
}
