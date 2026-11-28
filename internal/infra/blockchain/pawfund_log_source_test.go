package blockchain

import (
	"context"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

type pawfundLogClientStub struct {
	head          uint64
	logs          []types.Log
	filterErr     error
	query         ethereum.FilterQuery
	headerLookups []uint64
}

func (s *pawfundLogClientStub) BlockNumber(context.Context) (uint64, error) {
	return s.head, nil
}

func (s *pawfundLogClientStub) FilterLogs(_ context.Context, query ethereum.FilterQuery) ([]types.Log, error) {
	s.query = query
	return s.logs, s.filterErr
}

func (s *pawfundLogClientStub) HeaderByNumber(_ context.Context, number *big.Int) (*types.Header, error) {
	s.headerLookups = append(s.headerLookups, number.Uint64())
	return &types.Header{Number: number, Time: uint64(testBlockTime.Unix())}, nil
}

func TestPawfundLogSourceFetchLogs(t *testing.T) {
	txHash := common.HexToHash(testTxHash)
	donation := types.Log{
		Address:        common.HexToAddress(testPawfundAddress),
		Topics:         []common.Hash{common.HexToHash(topicDonationReceived), common.HexToHash(testCampaignTopic)},
		Data:           []byte{0x01, 0x02},
		BlockNumber:    31_000_000,
		TxHash:         txHash,
		Index:          7,
		BlockTimestamp: uint64(testBlockTime.Add(time.Minute).Unix()),
	}
	withoutTimestamp := donation
	withoutTimestamp.Index = 8
	withoutTimestamp.BlockTimestamp = 0
	sameBlockWithoutTimestamp := withoutTimestamp
	sameBlockWithoutTimestamp.Index = 9
	removed := donation
	removed.Index = 10
	removed.Removed = true

	client := &pawfundLogClientStub{logs: []types.Log{donation, withoutTimestamp, sameBlockWithoutTimestamp, removed}}
	source, err := newPawfundLogSource(client, testPawfundAddress)
	if err != nil {
		t.Fatalf("newPawfundLogSource() error = %v", err)
	}

	logs, err := source.FetchLogs(context.Background(), 31_000_000, 31_000_199)
	if err != nil {
		t.Fatalf("FetchLogs() error = %v", err)
	}

	if client.query.FromBlock.Uint64() != 31_000_000 || client.query.ToBlock.Uint64() != 31_000_199 {
		t.Fatalf("query range = %s-%s", client.query.FromBlock, client.query.ToBlock)
	}
	if len(client.query.Addresses) != 1 || client.query.Addresses[0] != common.HexToAddress(testPawfundAddress) {
		t.Fatalf("query addresses = %v", client.query.Addresses)
	}
	var gotTopics []string
	for _, topic := range client.query.Topics[0] {
		gotTopics = append(gotTopics, topic.Hex())
	}
	slices.Sort(gotTopics)
	wantTopics := []string{topicCampaignCreated, topicDonationReceived, topicWithdrawal, topicCampaignCancelled, topicRefundClaimed}
	slices.Sort(wantTopics)
	if len(client.query.Topics) != 1 || !slices.Equal(gotTopics, wantTopics) {
		t.Fatalf("query topics = %v, want %v", gotTopics, wantTopics)
	}

	want := []domain.ChainLog{
		{
			Address:     testPawfundAddress,
			Topics:      []string{topicDonationReceived, testCampaignTopic},
			Data:        "0x0102",
			TxHash:      testTxHash,
			LogIndex:    7,
			BlockNumber: 31_000_000,
			BlockTime:   testBlockTime.Add(time.Minute),
		},
		{
			Address:     testPawfundAddress,
			Topics:      []string{topicDonationReceived, testCampaignTopic},
			Data:        "0x0102",
			TxHash:      testTxHash,
			LogIndex:    8,
			BlockNumber: 31_000_000,
			BlockTime:   testBlockTime,
		},
		{
			Address:     testPawfundAddress,
			Topics:      []string{topicDonationReceived, testCampaignTopic},
			Data:        "0x0102",
			TxHash:      testTxHash,
			LogIndex:    9,
			BlockNumber: 31_000_000,
			BlockTime:   testBlockTime,
		},
	}
	if len(logs) != len(want) {
		t.Fatalf("FetchLogs() returned %d logs, want %d", len(logs), len(want))
	}
	for i := range want {
		got := logs[i]
		if got.Address != want[i].Address || !slices.Equal(got.Topics, want[i].Topics) || got.Data != want[i].Data ||
			got.TxHash != want[i].TxHash || got.LogIndex != want[i].LogIndex || got.BlockNumber != want[i].BlockNumber ||
			!got.BlockTime.Equal(want[i].BlockTime) {
			t.Fatalf("log %d = %+v, want %+v", i, got, want[i])
		}
	}
	if !slices.Equal(client.headerLookups, []uint64{31_000_000}) {
		t.Fatalf("header lookups = %v, want one for block 31000000", client.headerLookups)
	}
}

func TestPawfundLogSourceFetchLogsErrors(t *testing.T) {
	client := &pawfundLogClientStub{filterErr: errors.New("block range too large")}
	source, err := newPawfundLogSource(client, testPawfundAddress)
	if err != nil {
		t.Fatalf("newPawfundLogSource() error = %v", err)
	}
	if _, err := source.FetchLogs(context.Background(), 10, 9); err == nil {
		t.Fatal("FetchLogs() with an empty range error = nil")
	}
	if _, err := source.FetchLogs(context.Background(), 1, 300); err == nil || !strings.Contains(err.Error(), "block range too large") {
		t.Fatalf("FetchLogs() error = %v, want rpc error", err)
	}
	if _, err := newPawfundLogSource(client, "pawfund"); err == nil {
		t.Fatal("newPawfundLogSource() with invalid address error = nil")
	}
}

func TestPawfundLogSourceLatestBlockNumber(t *testing.T) {
	source, err := newPawfundLogSource(&pawfundLogClientStub{head: 31_000_500}, testPawfundAddress)
	if err != nil {
		t.Fatalf("newPawfundLogSource() error = %v", err)
	}
	if got, err := source.LatestBlockNumber(context.Background()); err != nil || got != 31_000_500 {
		t.Fatalf("LatestBlockNumber() = %d, %v", got, err)
	}
}
