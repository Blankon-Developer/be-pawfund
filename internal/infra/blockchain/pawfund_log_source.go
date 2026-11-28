package blockchain

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
)

// pawfundLogClient is the part of an RPC client the log source uses.
type pawfundLogClient interface {
	BlockNumber(ctx context.Context) (uint64, error)
	FilterLogs(ctx context.Context, query ethereum.FilterQuery) ([]types.Log, error)
	HeaderByNumber(ctx context.Context, number *big.Int) (*types.Header, error)
}

// PawfundLogSource reads Pawfund campaign logs with eth_getLogs.
type PawfundLogSource struct {
	client  pawfundLogClient
	address common.Address
	topics  []common.Hash
	close   func()
}

func NewPawfundLogSource(ctx context.Context, rpcURL, pawfundAddress string) (*PawfundLogSource, error) {
	rpcURL = strings.TrimSpace(rpcURL)
	if rpcURL == "" {
		return nil, fmt.Errorf("blockchain: pawfund log source: rpc url is required")
	}
	client, err := ethclient.DialContext(ctx, rpcURL)
	if err != nil {
		return nil, fmt.Errorf("blockchain: pawfund log source: dial rpc: %w", err)
	}
	source, err := newPawfundLogSource(client, pawfundAddress)
	if err != nil {
		client.Close()
		return nil, err
	}
	source.close = client.Close
	return source, nil
}

func newPawfundLogSource(client pawfundLogClient, pawfundAddress string) (*PawfundLogSource, error) {
	pawfundAddress = strings.TrimSpace(pawfundAddress)
	if !common.IsHexAddress(pawfundAddress) {
		return nil, fmt.Errorf("blockchain: pawfund log source: pawfund address is invalid")
	}
	parsed, err := ParsePawfundABI()
	if err != nil {
		return nil, err
	}
	topics := make([]common.Hash, 0, len(pawfundCampaignEventTypes))
	for name := range pawfundCampaignEventTypes {
		event, ok := parsed.Events[name]
		if !ok {
			return nil, fmt.Errorf("blockchain: pawfund log source: event %q is not in abi", name)
		}
		topics = append(topics, event.ID)
	}
	return &PawfundLogSource{
		client:  client,
		address: common.HexToAddress(pawfundAddress),
		topics:  topics,
	}, nil
}

// LatestBlockNumber returns the chain head.
func (s *PawfundLogSource) LatestBlockNumber(ctx context.Context) (uint64, error) {
	number, err := s.client.BlockNumber(ctx)
	if err != nil {
		return 0, fmt.Errorf("blockchain: latest block number: %w", err)
	}
	return number, nil
}

// FetchLogs returns the Pawfund campaign logs in [fromBlock, toBlock], skipping logs removed by a
// reorg. A log without a block timestamp gets it from its block header.
func (s *PawfundLogSource) FetchLogs(ctx context.Context, fromBlock, toBlock uint64) ([]domain.ChainLog, error) {
	if toBlock < fromBlock {
		return nil, fmt.Errorf("blockchain: fetch pawfund logs: block range %d-%d is empty", fromBlock, toBlock)
	}
	logs, err := s.client.FilterLogs(ctx, ethereum.FilterQuery{
		FromBlock: new(big.Int).SetUint64(fromBlock),
		ToBlock:   new(big.Int).SetUint64(toBlock),
		Addresses: []common.Address{s.address},
		Topics:    [][]common.Hash{s.topics},
	})
	if err != nil {
		return nil, fmt.Errorf("blockchain: fetch pawfund logs %d-%d: %w", fromBlock, toBlock, err)
	}

	blockTimes := make(map[uint64]time.Time)
	chainLogs := make([]domain.ChainLog, 0, len(logs))
	for _, log := range logs {
		if log.Removed {
			continue
		}
		blockTime, err := s.blockTime(ctx, log, blockTimes)
		if err != nil {
			return nil, err
		}
		topics := make([]string, 0, len(log.Topics))
		for _, topic := range log.Topics {
			topics = append(topics, topic.Hex())
		}
		chainLogs = append(chainLogs, domain.ChainLog{
			Address:     log.Address.Hex(),
			Topics:      topics,
			Data:        hexutil.Encode(log.Data),
			TxHash:      log.TxHash.Hex(),
			LogIndex:    int(log.Index),
			BlockNumber: int(log.BlockNumber),
			BlockTime:   blockTime,
		})
	}
	return chainLogs, nil
}

func (s *PawfundLogSource) blockTime(ctx context.Context, log types.Log, cache map[uint64]time.Time) (time.Time, error) {
	if log.BlockTimestamp != 0 {
		return time.Unix(int64(log.BlockTimestamp), 0).UTC(), nil
	}
	if cached, ok := cache[log.BlockNumber]; ok {
		return cached, nil
	}
	header, err := s.client.HeaderByNumber(ctx, new(big.Int).SetUint64(log.BlockNumber))
	if err != nil {
		return time.Time{}, fmt.Errorf("blockchain: block %d header: %w", log.BlockNumber, err)
	}
	blockTime := time.Unix(int64(header.Time), 0).UTC()
	cache[log.BlockNumber] = blockTime
	return blockTime, nil
}

// Close releases the RPC connection.
func (s *PawfundLogSource) Close() {
	if s != nil && s.close != nil {
		s.close()
	}
}
