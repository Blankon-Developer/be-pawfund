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
	"strings"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/Blankon-Developer/be-pawfund/internal/http/httpx"
	"github.com/Blankon-Developer/be-pawfund/internal/service"
)

const (
	alchemySignatureHeader      = "X-Alchemy-Signature"
	maxAlchemyWebhookBodyBytes  = 5 << 20
	alchemyWebhookBodyLimitText = "Request body exceeds the 5 MiB limit."
)

type ChainLogApplier interface {
	ApplyLogs(ctx context.Context, logs []domain.ChainLog) (service.ChainEventSummary, error)
}

// AlchemyWebhookHandler receives Alchemy Custom Webhook deliveries of Pawfund logs.
type AlchemyWebhookHandler struct {
	signingKey []byte
	applier    ChainLogApplier
	httpx.Responder
}

// NewAlchemyWebhookHandler returns a handler that answers 503 while signingKey is empty.
func NewAlchemyWebhookHandler(signingKey string, applier ChainLogApplier, logger *slog.Logger) *AlchemyWebhookHandler {
	return &AlchemyWebhookHandler{
		signingKey: []byte(strings.TrimSpace(signingKey)),
		applier:    applier,
		Responder:  httpx.NewResponder(logger),
	}
}

type alchemyWebhookResponse struct {
	WebhookID   string `json:"webhookId"`
	EventID     string `json:"eventId"`
	BlockNumber int    `json:"blockNumber"`
	service.ChainEventSummary
}

func (h *AlchemyWebhookHandler) HandleAlchemyWebhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	if len(h.signingKey) == 0 || h.applier == nil {
		h.Error(w, http.StatusServiceUnavailable, "WEBHOOK_NOT_CONFIGURED", "The Alchemy webhook is not configured.", nil)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAlchemyWebhookBodyBytes))
	if err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			h.Error(w, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", alchemyWebhookBodyLimitText, nil)
			return
		}
		h.Error(w, http.StatusBadRequest, "INVALID_REQUEST", "Request body could not be read.", nil)
		return
	}

	if !validAlchemySignature(h.signingKey, body, r.Header.Get(alchemySignatureHeader)) {
		h.Error(w, http.StatusUnauthorized, "INVALID_SIGNATURE", "The webhook signature is missing or invalid.", nil)
		return
	}

	var request alchemyWebhookRequest
	if err := json.Unmarshal(body, &request); err != nil {
		h.Logger.Warn("invalid alchemy webhook body", "error", err)
		h.Error(w, http.StatusBadRequest, "INVALID_REQUEST", "Request body must contain one valid JSON object.", nil)
		return
	}
	blockNumber, logs, err := request.chainLogs()
	if err != nil {
		h.Logger.Warn("invalid alchemy webhook block", "webhookId", request.WebhookID, "eventId", request.ID, "error", err)
		h.Error(w, http.StatusBadRequest, "INVALID_REQUEST", "Request body must contain event.data.block with its logs.", nil)
		return
	}

	summary, err := h.applier.ApplyLogs(r.Context(), logs)
	if err != nil {
		h.Logger.Error(
			"alchemy webhook not fully applied",
			"webhookId", request.WebhookID,
			"eventId", request.ID,
			"blockNumber", blockNumber,
			"failed", summary.Failed,
			"error", err,
		)
		h.InternalError(w)
		return
	}

	h.Success(w, http.StatusOK, "WEBHOOK_PROCESSED", "Webhook processed.", alchemyWebhookResponse{
		WebhookID:         request.WebhookID,
		EventID:           request.ID,
		BlockNumber:       blockNumber,
		ChainEventSummary: summary,
	})
}

// validAlchemySignature reports whether signature is the hex HMAC-SHA256 of body keyed with key.
func validAlchemySignature(key, body []byte, signature string) bool {
	given, err := hex.DecodeString(strings.TrimSpace(signature))
	if err != nil || len(given) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	return hmac.Equal(given, mac.Sum(nil))
}
