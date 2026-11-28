package blockchain

import (
	_ "embed"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/google/uuid"
)

// pawfundABIJSON is `forge inspect Pawfund abi --json` from sc-pawfund-monolith.
//
//go:embed abi/pawfund.json
var pawfundABIJSON []byte

const (
	pawfundCreateCampaignMethod   = "createCampaign"
	pawfundCampaignCreatedEvent   = "CampaignCreated"
	pawfundDonationReceivedEvent  = "DonationReceived"
	pawfundWithdrawalEvent        = "Withdrawal"
	pawfundCampaignCancelledEvent = "CampaignCancelled"
	pawfundRefundClaimedEvent     = "RefundClaimed"
)

// ParsePawfundABI parses the embedded Pawfund contract ABI.
func ParsePawfundABI() (abi.ABI, error) {
	parsed, err := abi.JSON(strings.NewReader(string(pawfundABIJSON)))
	if err != nil {
		return abi.ABI{}, fmt.Errorf("blockchain: parse pawfund abi: %w", err)
	}
	return parsed, nil
}

// CampaignIDToBytes16Hex hex-encodes the campaign UUID bytes as the contract's bytes16 campaign id.
func CampaignIDToBytes16Hex(id uuid.UUID) string {
	return "0x" + hex.EncodeToString(id[:])
}

func uuidToBytes16(id uuid.UUID) [16]byte {
	var out [16]byte
	copy(out[:], id[:])
	return out
}

// campaignIDTopic is the indexed bytes16 campaign id: left-aligned, zero padded on the right.
func campaignIDTopic(id uuid.UUID) common.Hash {
	var topic common.Hash
	copy(topic[:16], id[:])
	return topic
}

func indexedAddressFromTopic(topic common.Hash) common.Address {
	return common.BytesToAddress(topic.Bytes()[12:])
}
