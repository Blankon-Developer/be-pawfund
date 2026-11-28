//go:build integration

package integration_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/app"
	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/Blankon-Developer/be-pawfund/internal/http/handler"
	"github.com/Blankon-Developer/be-pawfund/internal/http/routes"
	"github.com/Blankon-Developer/be-pawfund/internal/infra/blockchain"
	"github.com/Blankon-Developer/be-pawfund/internal/infra/database"
	"github.com/Blankon-Developer/be-pawfund/internal/service"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/google/uuid"
)

const integrationAlchemySigningKey = "whsec_integration_signing_key"

var (
	integrationFundraiserAccount = common.HexToAddress("0x00000000000000000000000000000000000000f1")
	integrationDonorAccount      = common.HexToAddress("0x00000000000000000000000000000000000000d1")
	integrationGuestAccount      = common.HexToAddress("0x00000000000000000000000000000000000000d2")
)

func TestAlchemyWebhookAppliesDonationsOnceAndInChainOrder(t *testing.T) {
	cleanDatabase(t)
	t.Cleanup(func() { cleanDatabase(t) })

	fundraiserRepo := database.NewPostgresFundraiserRepository(testDatabase)
	fundraiser := newFundraiser("webhook-donations@example.com", "0xWebhookDonationFundraiser", nil)
	mustCreateFundraiser(t, fundraiserRepo, fundraiser)
	campaignID := mustCreatePublicListedCampaign(
		t, fundraiser.ID, "Webhook Donations", "Webhook donation campaign",
		domain.CampaignStatusActive, 10_000, 0, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
	)
	supporterRepo := database.NewPostgresSupporterRepository(testDatabase)
	// Stored lowercase: linking by wallet must ignore checksum casing.
	donor := newSupporter("webhook-donor@example.com", "0x00000000000000000000000000000000000000d1", nil)
	mustCreateSupporter(t, supporterRepo, donor)

	router := newAlchemyWebhookIntegrationRouter(t)
	newer := alchemyBlockPayload(101, alchemyTestDonation(campaignID, integrationGuestAccount, 3, 200, 300, 2))
	older := alchemyBlockPayload(100, alchemyTestDonation(campaignID, integrationDonorAccount, 0, 100, 100, 1))

	// The newer block arrives first; the older one must not roll the totals back.
	assertWebhookSummary(t, postSignedAlchemyWebhook(t, router, newer), service.ChainEventSummary{Received: 1, Applied: 1})
	assertWebhookSummary(t, postSignedAlchemyWebhook(t, router, older), service.ChainEventSummary{Received: 1, Applied: 1})
	assertCampaignTotals(t, campaignID, 300, 2, 101, 3)

	// Alchemy redelivers the same body: 2xx with nothing written twice.
	assertWebhookSummary(t, postSignedAlchemyWebhook(t, router, newer), service.ChainEventSummary{Received: 1, Duplicates: 1})
	assertCampaignTotals(t, campaignID, 300, 2, 101, 3)
	if got := countRows(t, `SELECT COUNT(*) FROM donations WHERE campaign_id = $1`, campaignID); got != 2 {
		t.Fatalf("donations = %d, want 2", got)
	}
	if got := countRows(t, `SELECT COUNT(*) FROM blockchain_events WHERE type = 'donation_created'`); got != 2 {
		t.Fatalf("donation events = %d, want 2", got)
	}

	var linkedSupporter uuid.NullUUID
	var donorAddress string
	var amount int64
	if err := testDatabase.QueryRowContext(t.Context(), `
		SELECT d.supporter_id, d.donor_address, d.amount
		FROM donations d
		JOIN blockchain_events e ON e.id = d.event_id
		WHERE e.block_number = 100`).Scan(&linkedSupporter, &donorAddress, &amount); err != nil {
		t.Fatalf("load older donation: %v", err)
	}
	if !linkedSupporter.Valid || linkedSupporter.UUID != donor.ID || donorAddress != integrationDonorAccount.Hex() || amount != 100 {
		t.Fatalf("older donation = supporter %v, donor %s, amount %d", linkedSupporter, donorAddress, amount)
	}
	if got := countRows(t, `SELECT COUNT(*) FROM donations WHERE supporter_id IS NULL AND donor_address = $1`,
		integrationGuestAccount.Hex()); got != 1 {
		t.Fatalf("guest donations = %d, want 1", got)
	}

	// Logs of one block delivered out of index order still end on the highest log's totals.
	sameBlock := alchemyBlockPayload(
		102,
		alchemyTestDonation(campaignID, integrationGuestAccount, 5, 150, 600, 2),
		alchemyTestDonation(campaignID, integrationDonorAccount, 4, 150, 450, 2),
	)
	assertWebhookSummary(t, postSignedAlchemyWebhook(t, router, sameBlock), service.ChainEventSummary{Received: 2, Applied: 2})
	assertCampaignTotals(t, campaignID, 600, 2, 102, 5)
}

func TestAlchemyWebhookSkipsUnknownCampaignsAndUnrelatedLogs(t *testing.T) {
	cleanDatabase(t)
	t.Cleanup(func() { cleanDatabase(t) })

	router := newAlchemyWebhookIntegrationRouter(t)
	otherEmitter := alchemyTestDonation(uuid.New(), integrationDonorAccount, 1, 100, 100, 1)
	otherEmitter["account"] = map[string]any{"address": "0x00000000000000000000000000000000000000c1"}
	tokenRecovered := alchemyTestLog(2, []string{
		pawfundTopic("TokenRecovered"),
		addressTopic(integrationDonorAccount),
		addressTopic(integrationFundraiserAccount),
	}, 5)

	body := alchemyBlockPayload(
		200,
		alchemyTestDonation(uuid.New(), integrationDonorAccount, 0, 100, 100, 1),
		otherEmitter,
		tokenRecovered,
	)
	assertWebhookSummary(t, postSignedAlchemyWebhook(t, router, body), service.ChainEventSummary{
		Received:        3,
		UnknownCampaign: 1,
		Ignored:         2,
	})
	if got := countRows(t, `SELECT COUNT(*) FROM blockchain_events`); got != 0 {
		t.Fatalf("blockchain events = %d, want 0", got)
	}
	if got := countRows(t, `SELECT COUNT(*) FROM donations`); got != 0 {
		t.Fatalf("donations = %d, want 0", got)
	}
}

func TestAlchemyWebhookAppliesCampaignLifecycle(t *testing.T) {
	cleanDatabase(t)
	t.Cleanup(func() { cleanDatabase(t) })

	fundraiserRepo := database.NewPostgresFundraiserRepository(testDatabase)
	fundraiser := newFundraiser("webhook-lifecycle@example.com", integrationFundraiserAccount.Hex(), nil)
	mustCreateFundraiser(t, fundraiserRepo, fundraiser)
	campaignRepo := database.NewPostgresCampaignRepository(testDatabase)
	pending, err := campaignRepo.CreatePending(
		t.Context(),
		fundraiser.WalletAddress,
		newPendingCampaign(time.Now().UTC().Add(30*24*time.Hour), "webhook-lifecycle"),
		time.Now().UTC(),
	)
	if err != nil {
		t.Fatalf("create pending campaign: %v", err)
	}
	campaignID := pending.ID
	router := newAlchemyWebhookIntegrationRouter(t)

	// A cancellation seen before the campaign's creation is retried rather than dropped.
	cancelled := alchemyBlockPayload(305, alchemyTestLog(0, []string{
		pawfundTopic("CampaignCancelled"),
		campaignTopic(campaignID),
		addressTopic(integrationFundraiserAccount),
	}, 250, 50))
	response := postSignedAlchemyWebhook(t, router, cancelled)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("early cancel status = %d, want 500; body: %s", response.Code, response.Body.String())
	}
	assertCampaignStatus(t, campaignID, domain.CampaignStatusPending)
	if got := countRows(t, `SELECT COUNT(*) FROM blockchain_events`); got != 0 {
		t.Fatalf("blockchain events after early cancel = %d, want 0", got)
	}

	created := alchemyBlockPayload(300, alchemyTestLog(2, []string{
		pawfundTopic("CampaignCreated"),
		campaignTopic(campaignID),
		addressTopic(integrationFundraiserAccount),
	}, pending.GoalAmount, pending.EndAt.Unix()))
	assertWebhookSummary(t, postSignedAlchemyWebhook(t, router, created), service.ChainEventSummary{Received: 1, Applied: 1})
	assertCampaignStatus(t, campaignID, domain.CampaignStatusActive)
	var contractAddress string
	var createdTxHash string
	if err := testDatabase.QueryRowContext(t.Context(), `
		SELECT c.contract_address, e.tx_hash
		FROM campaigns c
		JOIN blockchain_events e ON e.id = c.event_id
		WHERE c.id = $1`, campaignID).Scan(&contractAddress, &createdTxHash); err != nil {
		t.Fatalf("load activated campaign: %v", err)
	}
	if contractAddress != integrationPawfundAddress || createdTxHash != alchemyTestTxHash(300, 2) {
		t.Fatalf("activated campaign contract = %s, tx = %s", contractAddress, createdTxHash)
	}

	// The deployer finishing after the webhook keeps the webhook's activation.
	if err := campaignRepo.CompleteDeployment(t.Context(), campaignID, domain.BlockchainEvent{
		ID:          uuid.New(),
		TxHash:      alchemyTestTxHash(300, 2),
		LogIndex:    2,
		Type:        domain.BlockchainEventTypeCampaignCreated,
		BlockNumber: 300,
		CreatedAt:   alchemyTestBlockTime(300),
	}, integrationPawfundAddress); err != nil {
		t.Fatalf("CompleteDeployment() after webhook error = %v", err)
	}

	withdrawal := alchemyBlockPayload(302, alchemyTestLog(1, []string{
		pawfundTopic("Withdrawal"),
		campaignTopic(campaignID),
		addressTopic(integrationFundraiserAccount),
	}, 40, 40))
	refund := alchemyBlockPayload(306, alchemyTestLog(0, []string{
		pawfundTopic("RefundClaimed"),
		campaignTopic(campaignID),
		addressTopic(integrationDonorAccount),
	}, 75, 75))
	assertWebhookSummary(t, postSignedAlchemyWebhook(t, router, withdrawal), service.ChainEventSummary{Received: 1, Applied: 1})
	assertWebhookSummary(t, postSignedAlchemyWebhook(t, router, cancelled), service.ChainEventSummary{Received: 1, Applied: 1})
	assertWebhookSummary(t, postSignedAlchemyWebhook(t, router, refund), service.ChainEventSummary{Received: 1, Applied: 1})
	assertCampaignStatus(t, campaignID, domain.CampaignStatusCancelled)

	var withdrawnAmount int64
	var withdrawnAt time.Time
	if err := testDatabase.QueryRowContext(t.Context(),
		`SELECT amount, created_at FROM withdrawals WHERE campaign_id = $1`, campaignID,
	).Scan(&withdrawnAmount, &withdrawnAt); err != nil {
		t.Fatalf("load withdrawal: %v", err)
	}
	if withdrawnAmount != 40 || !withdrawnAt.Equal(alchemyTestBlockTime(302)) {
		t.Fatalf("withdrawal = %d at %s", withdrawnAmount, withdrawnAt)
	}

	var refundedAmount int64
	var refundedTo string
	if err := testDatabase.QueryRowContext(t.Context(),
		`SELECT amount, donor_address FROM refunds WHERE campaign_id = $1`, campaignID,
	).Scan(&refundedAmount, &refundedTo); err != nil {
		t.Fatalf("load refund: %v", err)
	}
	if refundedAmount != 75 || refundedTo != integrationDonorAccount.Hex() {
		t.Fatalf("refund = %d to %s", refundedAmount, refundedTo)
	}
	if got := countRows(t, `SELECT COUNT(*) FROM blockchain_events`); got != 4 {
		t.Fatalf("blockchain events = %d, want 4", got)
	}
}

func TestAlchemyWebhookRejectsInvalidSignature(t *testing.T) {
	cleanDatabase(t)
	t.Cleanup(func() { cleanDatabase(t) })

	fundraiserRepo := database.NewPostgresFundraiserRepository(testDatabase)
	fundraiser := newFundraiser("webhook-signature@example.com", "0xWebhookSignatureFundraiser", nil)
	mustCreateFundraiser(t, fundraiserRepo, fundraiser)
	campaignID := mustCreatePublicListedCampaign(
		t, fundraiser.ID, "Webhook Signature", "Webhook signature campaign",
		domain.CampaignStatusActive, 10_000, 0, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
	)
	router := newAlchemyWebhookIntegrationRouter(t)
	body := alchemyBlockPayload(400, alchemyTestDonation(campaignID, integrationDonorAccount, 0, 100, 100, 1))

	for name, signature := range map[string]string{
		"missing":     "",
		"another key": signAlchemyPayload("whsec_other", body),
	} {
		t.Run(name, func(t *testing.T) {
			response := postAlchemyWebhook(t, router, body, signature)
			result := decodeAuthEndpointResult(t, response)
			if result.HTTPStatus != http.StatusUnauthorized || result.Code != "INVALID_SIGNATURE" {
				t.Fatalf("status = %d, code = %s", result.HTTPStatus, result.Code)
			}
		})
	}
	if got := countRows(t, `SELECT COUNT(*) FROM donations`); got != 0 {
		t.Fatalf("donations = %d, want 0", got)
	}
}

func newAlchemyWebhookIntegrationRouter(t *testing.T) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	decoder, err := blockchain.NewPawfundEventDecoder(integrationPawfundAddress)
	if err != nil {
		t.Fatalf("create pawfund event decoder: %v", err)
	}
	chainEvents := service.NewChainEventService(
		decoder,
		database.NewPostgresChainEventRepository(testDatabase),
		uuid.NewV7,
		logger,
	)
	application := &app.Application{
		AlchemyWebhook: handler.NewAlchemyWebhookHandler(integrationAlchemySigningKey, chainEvents, logger),
		// The webhook route is public; the authenticated group only needs a middleware to mount.
		Authenticate: func(next http.Handler) http.Handler { return next },
	}
	return routes.Setup(application, logger)
}

func postSignedAlchemyWebhook(t *testing.T, router http.Handler, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	return postAlchemyWebhook(t, router, body, signAlchemyPayload(integrationAlchemySigningKey, body))
}

func postAlchemyWebhook(t *testing.T, router http.Handler, body []byte, signature string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/v1/webhooks/alchemy", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	if signature != "" {
		request.Header.Set("X-Alchemy-Signature", signature)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func signAlchemyPayload(key string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func assertWebhookSummary(t *testing.T, response *httptest.ResponseRecorder, want service.ChainEventSummary) {
	t.Helper()
	result := decodeAuthEndpointResult(t, response)
	if result.HTTPStatus != http.StatusOK || result.Code != "WEBHOOK_PROCESSED" {
		t.Fatalf("webhook status = %d, code = %s; body: %s", result.HTTPStatus, result.Code, result.Body)
	}
	var got service.ChainEventSummary
	if err := json.Unmarshal(result.Data, &got); err != nil {
		t.Fatalf("decode webhook summary: %v", err)
	}
	if got != want {
		t.Fatalf("webhook summary = %+v, want %+v", got, want)
	}
}

func assertCampaignTotals(t *testing.T, campaignID uuid.UUID, raised int64, donors int, block int64, logIndex int) {
	t.Helper()
	var gotRaised int64
	var gotDonors int
	var gotBlock sql.NullInt64
	var gotLogIndex sql.NullInt32
	if err := testDatabase.QueryRowContext(t.Context(), `
		SELECT raised_amount, donor_count, raised_block_number, raised_log_index
		FROM campaigns
		WHERE id = $1`, campaignID).Scan(&gotRaised, &gotDonors, &gotBlock, &gotLogIndex); err != nil {
		t.Fatalf("load campaign totals: %v", err)
	}
	if gotRaised != raised || gotDonors != donors || gotBlock.Int64 != block || int(gotLogIndex.Int32) != logIndex {
		t.Fatalf("campaign totals = raised %d, donors %d, position %d/%d; want %d, %d, %d/%d",
			gotRaised, gotDonors, gotBlock.Int64, gotLogIndex.Int32, raised, donors, block, logIndex)
	}
}

func assertCampaignStatus(t *testing.T, campaignID uuid.UUID, want domain.CampaignStatus) {
	t.Helper()
	var got domain.CampaignStatus
	if err := testDatabase.QueryRowContext(t.Context(),
		`SELECT status FROM campaigns WHERE id = $1`, campaignID,
	).Scan(&got); err != nil {
		t.Fatalf("load campaign status: %v", err)
	}
	if got != want {
		t.Fatalf("campaign status = %s, want %s", got, want)
	}
}

func countRows(t *testing.T, query string, args ...any) int {
	t.Helper()
	var count int
	if err := testDatabase.QueryRowContext(t.Context(), query, args...).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return count
}

// alchemyBlockPayload builds a Custom Webhook (GraphQL) delivery for one block.
func alchemyBlockPayload(blockNumber int, logs ...map[string]any) []byte {
	for _, log := range logs {
		log["transaction"] = map[string]any{
			"hash":   alchemyTestTxHash(blockNumber, log["index"].(int)),
			"index":  0,
			"status": 1,
		}
	}
	body, err := json.Marshal(map[string]any{
		"webhookId": "wh_integration",
		"id":        fmt.Sprintf("whevt_%d", blockNumber),
		"createdAt": "2026-11-29T06:00:00.000Z",
		"type":      "GRAPHQL",
		"event": map[string]any{
			"data": map[string]any{
				"block": map[string]any{
					"hash":      fmt.Sprintf("0x%064x", blockNumber),
					"number":    blockNumber,
					"timestamp": alchemyTestBlockTime(blockNumber).Unix(),
					"logs":      logs,
				},
			},
			"sequenceNumber": "10000000000578619000",
			"network":        "BASE_SEPOLIA",
		},
	})
	if err != nil {
		panic(err)
	}
	return body
}

func alchemyTestDonation(
	campaignID uuid.UUID,
	donor common.Address,
	logIndex int,
	amount, totalDonated, donorCount int64,
) map[string]any {
	return alchemyTestLog(logIndex, []string{
		pawfundTopic("DonationReceived"),
		campaignTopic(campaignID),
		addressTopic(donor),
	}, amount, totalDonated, donorCount)
}

func alchemyTestLog(logIndex int, topics []string, words ...int64) map[string]any {
	var data []byte
	for _, word := range words {
		data = append(data, common.LeftPadBytes(big.NewInt(word).Bytes(), 32)...)
	}
	return map[string]any{
		"index":   logIndex,
		"topics":  topics,
		"data":    hexutil.Encode(data),
		"account": map[string]any{"address": integrationPawfundAddress},
	}
}

func alchemyTestTxHash(blockNumber, logIndex int) string {
	return fmt.Sprintf("0x%032x%032x", blockNumber, logIndex)
}

func alchemyTestBlockTime(blockNumber int) time.Time {
	return time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC).Add(time.Duration(blockNumber) * 2 * time.Second)
}

func pawfundTopic(name string) string {
	parsed, err := blockchain.ParsePawfundABI()
	if err != nil {
		panic(err)
	}
	event, ok := parsed.Events[name]
	if !ok {
		panic("unknown pawfund event " + name)
	}
	return event.ID.Hex()
}

// campaignTopic left-aligns the bytes16 campaignId in its topic, as Solidity does for indexed bytes16.
func campaignTopic(campaignID uuid.UUID) string {
	var topic common.Hash
	copy(topic[:16], campaignID[:])
	return topic.Hex()
}

func addressTopic(address common.Address) string {
	return common.BytesToHash(address.Bytes()).Hex()
}
