package handler

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
)

// alchemyWebhookRequest is the part of an Alchemy Custom Webhook (GraphQL) payload the receiver
// reads. Other fields are ignored so the webhook's GraphQL query can select more.
type alchemyWebhookRequest struct {
	WebhookID string               `json:"webhookId"`
	ID        string               `json:"id"`
	Type      string               `json:"type"`
	Event     *alchemyWebhookEvent `json:"event"`
}

type alchemyWebhookEvent struct {
	Data    *alchemyWebhookData `json:"data"`
	Network string              `json:"network"`
}

type alchemyWebhookData struct {
	Block *alchemyBlock `json:"block"`
}

type alchemyBlock struct {
	Hash      string        `json:"hash"`
	Number    alchemyNumber `json:"number"`
	Timestamp alchemyNumber `json:"timestamp"`
	Logs      []alchemyLog  `json:"logs"`
}

type alchemyLog struct {
	Data        string             `json:"data"`
	Topics      []string           `json:"topics"`
	Index       *alchemyNumber     `json:"index"`
	Account     alchemyAccount     `json:"account"`
	Transaction alchemyTransaction `json:"transaction"`
}

type alchemyAccount struct {
	Address string `json:"address"`
}

type alchemyTransaction struct {
	Hash string `json:"hash"`
}

// alchemyNumber accepts a non-negative integer as a JSON number, a decimal string, or a
// 0x-prefixed hex string, since GraphQL Long values and RPC quantities are both seen in payloads.
type alchemyNumber int64

func (n *alchemyNumber) UnmarshalJSON(raw []byte) error {
	text := strings.TrimSpace(string(raw))
	if text == "null" {
		return nil
	}
	if strings.HasPrefix(text, `"`) {
		unquoted, err := strconv.Unquote(text)
		if err != nil {
			return fmt.Errorf("invalid number %s", text)
		}
		text = strings.TrimSpace(unquoted)
	}

	base := 10
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		base, text = 16, text[2:]
	}
	value, err := strconv.ParseInt(text, base, 64)
	if err != nil || value < 0 {
		return fmt.Errorf("invalid non-negative integer %s", string(raw))
	}
	*n = alchemyNumber(value)
	return nil
}

// chainLogs validates the block and returns its logs in the shape the chain event service reads.
func (r alchemyWebhookRequest) chainLogs() (int, []domain.ChainLog, error) {
	if r.Event == nil || r.Event.Data == nil || r.Event.Data.Block == nil {
		return 0, nil, errors.New("event.data.block is required")
	}
	block := r.Event.Data.Block
	if block.Number <= 0 {
		return 0, nil, errors.New("event.data.block.number must be positive")
	}
	if block.Timestamp <= 0 {
		return 0, nil, errors.New("event.data.block.timestamp must be positive")
	}
	blockTime := time.Unix(int64(block.Timestamp), 0).UTC()

	logs := make([]domain.ChainLog, 0, len(block.Logs))
	for i, log := range block.Logs {
		if log.Index == nil {
			return 0, nil, fmt.Errorf("event.data.block.logs[%d].index is required", i)
		}
		logs = append(logs, domain.ChainLog{
			Address:     log.Account.Address,
			Topics:      log.Topics,
			Data:        log.Data,
			TxHash:      log.Transaction.Hash,
			LogIndex:    int(*log.Index),
			BlockNumber: int(block.Number),
			BlockTime:   blockTime,
		})
	}
	return int(block.Number), logs, nil
}
