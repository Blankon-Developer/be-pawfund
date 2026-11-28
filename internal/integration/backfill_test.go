//go:build integration

package integration_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/app"
	"github.com/Blankon-Developer/be-pawfund/internal/config"
	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/Blankon-Developer/be-pawfund/internal/infra/database"
	"github.com/Blankon-Developer/be-pawfund/internal/service"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

func TestRunBackfillAppliesHistoricalLogsIdempotently(t *testing.T) {
	cleanDatabase(t)
	t.Cleanup(func() { cleanDatabase(t) })

	fundraiserRepo := database.NewPostgresFundraiserRepository(testDatabase)
	fundraiser := newFundraiser("backfill@example.com", integrationFundraiserAccount.Hex(), nil)
	mustCreateFundraiser(t, fundraiserRepo, fundraiser)
	pending, err := database.NewPostgresCampaignRepository(testDatabase).CreatePending(
		t.Context(),
		fundraiser.WalletAddress,
		newPendingCampaign(time.Now().UTC().Add(30*24*time.Hour), "backfill"),
		time.Now().UTC(),
	)
	if err != nil {
		t.Fatalf("create pending campaign: %v", err)
	}

	logs := []rpcTestLog{
		{block: 1000, index: 0, withTimestamp: true, topics: []string{
			pawfundTopic("CampaignCreated"), campaignTopic(pending.ID), addressTopic(integrationFundraiserAccount),
		}, words: []int64{pending.GoalAmount, pending.EndAt.Unix()}},
		// No blockTimestamp: the block time comes from the header.
		{block: 1150, index: 1, topics: []string{
			pawfundTopic("DonationReceived"), campaignTopic(pending.ID), addressTopic(integrationDonorAccount),
		}, words: []int64{100, 100, 1}},
		{block: 1250, index: 0, withTimestamp: true, topics: []string{
			pawfundTopic("DonationReceived"), campaignTopic(pending.ID), addressTopic(integrationGuestAccount),
		}, words: []int64{50, 150, 2}},
	}
	rpc := newPawfundRPCTestServer(t, 5000, logs)

	cfg := config.BackfillConfig{
		DatabaseURL:    testDatabaseURL,
		ChainRPCURL:    rpc.server.URL,
		PawfundAddress: integrationPawfundAddress,
		StartBlock:     1000,
		ToBlock:        1299,
		BlockRange:     200,
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	summary, err := app.RunBackfill(t.Context(), cfg, logger)
	if err != nil {
		t.Fatalf("RunBackfill() error = %v", err)
	}
	if summary != (service.ChainEventSummary{Received: 3, Applied: 3}) {
		t.Fatalf("first backfill summary = %+v", summary)
	}
	if got := rpc.requestedRanges(); got != "1000-1199,1200-1299" {
		t.Fatalf("eth_getLogs ranges = %s, want 1000-1199,1200-1299", got)
	}
	assertCampaignStatus(t, pending.ID, domain.CampaignStatusActive)
	assertCampaignTotals(t, pending.ID, 150, 2, 1250, 0)

	var headerBlockTime time.Time
	if err := testDatabase.QueryRowContext(t.Context(),
		`SELECT created_at FROM blockchain_events WHERE block_number = 1150`,
	).Scan(&headerBlockTime); err != nil {
		t.Fatalf("load header-timed event: %v", err)
	}
	if !headerBlockTime.Equal(rpcTestBlockTime(1150)) {
		t.Fatalf("event time = %s, want %s", headerBlockTime, rpcTestBlockTime(1150))
	}

	// Rerunning, for example after a failure, stores nothing twice.
	summary, err = app.RunBackfill(t.Context(), cfg, logger)
	if err != nil {
		t.Fatalf("second RunBackfill() error = %v", err)
	}
	if summary != (service.ChainEventSummary{Received: 3, Duplicates: 3}) {
		t.Fatalf("second backfill summary = %+v", summary)
	}
	if got := countRows(t, `SELECT COUNT(*) FROM donations WHERE campaign_id = $1`, pending.ID); got != 2 {
		t.Fatalf("donations = %d, want 2", got)
	}
}

type rpcTestLog struct {
	block         uint64
	index         uint
	withTimestamp bool
	topics        []string
	words         []int64
}

type pawfundRPCTestServer struct {
	server *httptest.Server
	mu     sync.Mutex
	ranges []string
}

// newPawfundRPCTestServer answers the JSON-RPC calls the backfill makes: eth_chainId,
// eth_blockNumber, eth_getLogs (filtered by block range), and eth_getBlockByNumber.
func newPawfundRPCTestServer(t *testing.T, head uint64, logs []rpcTestLog) *pawfundRPCTestServer {
	t.Helper()
	rpc := &pawfundRPCTestServer{}
	rpc.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     json.RawMessage   `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var result any
		switch request.Method {
		case "eth_chainId":
			result = hexutil.EncodeUint64(campaignIntegrationChainID)
		case "eth_blockNumber":
			result = hexutil.EncodeUint64(head)
		case "eth_getLogs":
			var filter struct {
				FromBlock string           `json:"fromBlock"`
				ToBlock   string           `json:"toBlock"`
				Address   []common.Address `json:"address"`
			}
			if err := json.Unmarshal(request.Params[0], &filter); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			from, _ := hexutil.DecodeUint64(filter.FromBlock)
			to, _ := hexutil.DecodeUint64(filter.ToBlock)
			rpc.mu.Lock()
			rpc.ranges = append(rpc.ranges, fmt.Sprintf("%d-%d", from, to))
			rpc.mu.Unlock()
			matched := []map[string]any{}
			for _, log := range logs {
				if log.block >= from && log.block <= to {
					matched = append(matched, log.json())
				}
			}
			result = matched
		case "eth_getBlockByNumber":
			var number string
			if err := json.Unmarshal(request.Params[0], &number); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			block, _ := hexutil.DecodeUint64(number)
			result = rpcTestHeader(block)
		default:
			http.Error(w, "unsupported method "+request.Method, http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	}))
	t.Cleanup(rpc.server.Close)
	return rpc
}

func (s *pawfundRPCTestServer) requestedRanges() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.ranges, ",")
}

func (l rpcTestLog) json() map[string]any {
	var data []byte
	for _, word := range l.words {
		data = append(data, common.LeftPadBytes(big.NewInt(word).Bytes(), 32)...)
	}
	encoded := map[string]any{
		"address":          integrationPawfundAddress,
		"topics":           l.topics,
		"data":             hexutil.Encode(data),
		"blockNumber":      hexutil.EncodeUint64(l.block),
		"blockHash":        common.BigToHash(new(big.Int).SetUint64(l.block)).Hex(),
		"transactionHash":  alchemyTestTxHash(int(l.block), int(l.index)),
		"transactionIndex": "0x0",
		"logIndex":         hexutil.EncodeUint64(uint64(l.index)),
		"removed":          false,
	}
	if l.withTimestamp {
		encoded["blockTimestamp"] = hexutil.EncodeUint64(uint64(rpcTestBlockTime(l.block).Unix()))
	}
	return encoded
}

func rpcTestHeader(block uint64) map[string]any {
	zeroHash := common.Hash{}.Hex()
	return map[string]any{
		"parentHash":       zeroHash,
		"sha3Uncles":       zeroHash,
		"miner":            common.Address{}.Hex(),
		"stateRoot":        zeroHash,
		"transactionsRoot": zeroHash,
		"receiptsRoot":     zeroHash,
		"logsBloom":        hexutil.Encode(make([]byte, 256)),
		"difficulty":       "0x0",
		"number":           hexutil.EncodeUint64(block),
		"gasLimit":         "0x0",
		"gasUsed":          "0x0",
		"timestamp":        hexutil.EncodeUint64(uint64(rpcTestBlockTime(block).Unix())),
		"extraData":        "0x",
		"mixHash":          zeroHash,
		"nonce":            "0x0000000000000000",
		"hash":             common.BigToHash(new(big.Int).SetUint64(block)).Hex(),
	}
}

func rpcTestBlockTime(block uint64) time.Time {
	return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(block) * 2 * time.Second)
}
