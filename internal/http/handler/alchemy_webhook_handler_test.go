package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/Blankon-Developer/be-pawfund/internal/service"
)

const testAlchemySigningKey = "whsec_test_signing_key"

type chainLogApplierStub struct {
	summary service.ChainEventSummary
	err     error
	calls   int
	logs    []domain.ChainLog
}

func (s *chainLogApplierStub) ApplyLogs(_ context.Context, logs []domain.ChainLog) (service.ChainEventSummary, error) {
	s.calls++
	s.logs = logs
	return s.summary, s.err
}

func TestValidAlchemySignature(t *testing.T) {
	key := []byte(testAlchemySigningKey)
	body := []byte(`{"webhookId":"wh_1"}`)
	signature := signAlchemyBody(testAlchemySigningKey, body)

	tests := []struct {
		name      string
		key       []byte
		body      []byte
		signature string
		want      bool
	}{
		{"valid signature", key, body, signature, true},
		{"uppercase hex with whitespace", key, body, " " + strings.ToUpper(signature) + " ", true},
		{"wrong key", []byte("whsec_other"), body, signature, false},
		{"tampered body", key, []byte(`{"webhookId":"wh_2"}`), signature, false},
		{"missing signature", key, body, "", false},
		{"not hex", key, body, strings.Repeat("z", 64), false},
		{"truncated signature", key, body, signature[:62], false},
		{"0x-prefixed signature", key, body, "0x" + signature, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validAlchemySignature(tt.key, tt.body, tt.signature); got != tt.want {
				t.Fatalf("validAlchemySignature() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAlchemyNumberUnmarshalJSON(t *testing.T) {
	tests := []struct {
		raw     string
		want    alchemyNumber
		wantErr bool
	}{
		{raw: `31000000`, want: 31_000_000},
		{raw: `"31000000"`, want: 31_000_000},
		{raw: `"0x1d905c0"`, want: 31_000_000},
		{raw: `0`, want: 0},
		{raw: `null`, want: 0},
		{raw: `-1`, wantErr: true},
		{raw: `1.5`, wantErr: true},
		{raw: `"0xzz"`, wantErr: true},
		{raw: `true`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			var got alchemyNumber
			err := json.Unmarshal([]byte(tt.raw), &got)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Unmarshal(%s) error = nil, want error", tt.raw)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("Unmarshal(%s) = %d, %v; want %d", tt.raw, got, err, tt.want)
			}
		})
	}
}

func TestAlchemyWebhookHandlerAppliesBlockLogs(t *testing.T) {
	applier := &chainLogApplierStub{summary: service.ChainEventSummary{Received: 2, Applied: 1, Ignored: 1}}
	handler := newTestAlchemyWebhookHandler(testAlchemySigningKey, applier)
	body := `{
		"webhookId": "wh_123",
		"id": "whevt_456",
		"type": "GRAPHQL",
		"event": {
			"data": {
				"block": {
					"hash": "0xblock",
					"number": 31000000,
					"timestamp": "0x6929f560",
					"logs": [
						{
							"data": "0x01",
							"topics": ["0xaa", "0xbb"],
							"index": 0,
							"account": {"address": "0x64bD5192cB735CB25C082Db33730691E428fb9AB"},
							"transaction": {"hash": "0xtx1", "index": 2, "status": 1}
						},
						{
							"data": "0x",
							"topics": [],
							"index": "5",
							"account": {"address": "0x00000000000000000000000000000000000000c1"},
							"transaction": {"hash": "0xtx2"}
						}
					]
				}
			},
			"sequenceNumber": "10000000000578619000",
			"network": "BASE_SEPOLIA"
		}
	}`

	recorder := serveAlchemyWebhook(handler, body, signAlchemyBody(testAlchemySigningKey, []byte(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Code string `json:"code"`
		Data struct {
			WebhookID   string `json:"webhookId"`
			EventID     string `json:"eventId"`
			BlockNumber int    `json:"blockNumber"`
			Received    int    `json:"received"`
			Applied     int    `json:"applied"`
			Ignored     int    `json:"ignored"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Code != "WEBHOOK_PROCESSED" || response.Data.WebhookID != "wh_123" ||
		response.Data.EventID != "whevt_456" || response.Data.BlockNumber != 31_000_000 ||
		response.Data.Received != 2 || response.Data.Applied != 1 || response.Data.Ignored != 1 {
		t.Fatalf("response = %+v", response)
	}

	blockTime := time.Unix(0x6929f560, 0).UTC()
	want := []domain.ChainLog{
		{
			Address:     "0x64bD5192cB735CB25C082Db33730691E428fb9AB",
			Topics:      []string{"0xaa", "0xbb"},
			Data:        "0x01",
			TxHash:      "0xtx1",
			LogIndex:    0,
			BlockNumber: 31_000_000,
			BlockTime:   blockTime,
		},
		{
			Address:     "0x00000000000000000000000000000000000000c1",
			Topics:      []string{},
			Data:        "0x",
			TxHash:      "0xtx2",
			LogIndex:    5,
			BlockNumber: 31_000_000,
			BlockTime:   blockTime,
		},
	}
	if applier.calls != 1 || len(applier.logs) != len(want) {
		t.Fatalf("ApplyLogs calls = %d, logs = %+v", applier.calls, applier.logs)
	}
	for i := range want {
		got := applier.logs[i]
		if got.Address != want[i].Address || strings.Join(got.Topics, ",") != strings.Join(want[i].Topics, ",") ||
			got.Data != want[i].Data || got.TxHash != want[i].TxHash || got.LogIndex != want[i].LogIndex ||
			got.BlockNumber != want[i].BlockNumber || !got.BlockTime.Equal(want[i].BlockTime) {
			t.Fatalf("log %d = %+v, want %+v", i, got, want[i])
		}
	}
}

func TestAlchemyWebhookHandlerRejectsRequests(t *testing.T) {
	validBody := `{"webhookId":"wh_1","id":"whevt_1","event":{"data":{"block":{"number":1,"timestamp":1,"logs":[]}}}}`

	tests := []struct {
		name       string
		signingKey string
		applierErr error
		body       string
		signature  string
		wantStatus int
		wantCode   string
		wantCalls  int
	}{
		{
			name:       "webhook not configured",
			body:       validBody,
			signature:  signAlchemyBody(testAlchemySigningKey, []byte(validBody)),
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "WEBHOOK_NOT_CONFIGURED",
		},
		{
			name:       "missing signature",
			signingKey: testAlchemySigningKey,
			body:       validBody,
			wantStatus: http.StatusUnauthorized,
			wantCode:   "INVALID_SIGNATURE",
		},
		{
			name:       "signature from another key",
			signingKey: testAlchemySigningKey,
			body:       validBody,
			signature:  signAlchemyBody("whsec_other", []byte(validBody)),
			wantStatus: http.StatusUnauthorized,
			wantCode:   "INVALID_SIGNATURE",
		},
		{
			name:       "invalid JSON",
			signingKey: testAlchemySigningKey,
			body:       `{"event":`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name:       "missing block",
			signingKey: testAlchemySigningKey,
			body:       `{"event":{"data":{}}}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name:       "missing block timestamp",
			signingKey: testAlchemySigningKey,
			body:       `{"event":{"data":{"block":{"number":1,"logs":[]}}}}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name:       "missing log index",
			signingKey: testAlchemySigningKey,
			body:       `{"event":{"data":{"block":{"number":1,"timestamp":1,"logs":[{"topics":[]}]}}}}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name:       "body too large",
			signingKey: testAlchemySigningKey,
			body:       `{"pad":"` + strings.Repeat("a", maxAlchemyWebhookBodyBytes) + `"}`,
			wantStatus: http.StatusRequestEntityTooLarge,
			wantCode:   "REQUEST_TOO_LARGE",
		},
		{
			name:       "retryable apply failure",
			signingKey: testAlchemySigningKey,
			applierErr: errors.New("database unavailable"),
			body:       validBody,
			wantStatus: http.StatusInternalServerError,
			wantCode:   "INTERNAL_SERVER_ERROR",
			wantCalls:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			applier := &chainLogApplierStub{err: tt.applierErr}
			handler := newTestAlchemyWebhookHandler(tt.signingKey, applier)
			signature := tt.signature
			if signature == "" && tt.signingKey != "" && tt.wantCode != "INVALID_SIGNATURE" {
				signature = signAlchemyBody(tt.signingKey, []byte(tt.body))
			}

			recorder := serveAlchemyWebhook(handler, tt.body, signature)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			var response struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || response.Code != tt.wantCode {
				t.Fatalf("code = %q (%v), want %q", response.Code, err, tt.wantCode)
			}
			if applier.calls != tt.wantCalls {
				t.Fatalf("ApplyLogs calls = %d, want %d", applier.calls, tt.wantCalls)
			}
		})
	}
}

func newTestAlchemyWebhookHandler(signingKey string, applier ChainLogApplier) *AlchemyWebhookHandler {
	return NewAlchemyWebhookHandler(signingKey, applier, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func serveAlchemyWebhook(handler *AlchemyWebhookHandler, body, signature string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/v1/webhooks/alchemy", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if signature != "" {
		request.Header.Set(alchemySignatureHeader, signature)
	}
	recorder := httptest.NewRecorder()
	handler.HandleAlchemyWebhook(recorder, request)
	return recorder
}

func signAlchemyBody(key string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
