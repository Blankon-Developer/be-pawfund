package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// defaultBackfillBlockRange matches the 200-block eth_getLogs range cap of the public Base RPC.
const defaultBackfillBlockRange = 200

// BackfillConfig holds settings for the one-off Pawfund log backfill command.
type BackfillConfig struct {
	DatabaseURL    string
	ChainRPCURL    string
	PawfundAddress string
	// StartBlock is the first block to scan, normally the Pawfund deployment block.
	StartBlock uint64
	// ToBlock is the last block to scan; zero means the chain head when the command starts.
	ToBlock uint64
	// BlockRange is the number of blocks requested per eth_getLogs call.
	BlockRange uint64
}

// LoadBackfill reads backfill environment variables without requiring API or queue settings.
func LoadBackfill() (BackfillConfig, error) {
	return loadBackfill(os.Getenv)
}

func loadBackfill(getenv func(string) string) (BackfillConfig, error) {
	cfg := BackfillConfig{
		DatabaseURL:    strings.TrimSpace(getenv("DATABASE_URL")),
		ChainRPCURL:    strings.TrimSpace(getenv("CHAIN_RPC_URL")),
		PawfundAddress: strings.TrimSpace(getenv("PAWFUND_ADDRESS")),
		BlockRange:     defaultBackfillBlockRange,
	}

	if cfg.DatabaseURL == "" {
		return BackfillConfig{}, fmt.Errorf("config: DATABASE_URL is required")
	}
	if cfg.ChainRPCURL == "" {
		return BackfillConfig{}, fmt.Errorf("config: CHAIN_RPC_URL is required")
	}
	if cfg.PawfundAddress == "" {
		return BackfillConfig{}, fmt.Errorf("config: PAWFUND_ADDRESS is required")
	}
	if !isHexAddress(cfg.PawfundAddress) {
		return BackfillConfig{}, fmt.Errorf("config: PAWFUND_ADDRESS must be a 0x-prefixed 20-byte hex address")
	}

	rawStart := strings.TrimSpace(getenv("PAWFUND_START_BLOCK"))
	if rawStart == "" {
		return BackfillConfig{}, fmt.Errorf("config: PAWFUND_START_BLOCK is required")
	}
	start, err := strconv.ParseUint(rawStart, 10, 64)
	if err != nil {
		return BackfillConfig{}, fmt.Errorf("config: PAWFUND_START_BLOCK must be a non-negative integer")
	}
	cfg.StartBlock = start

	if rawTo := strings.TrimSpace(getenv("BACKFILL_TO_BLOCK")); rawTo != "" {
		to, err := strconv.ParseUint(rawTo, 10, 64)
		if err != nil || to < cfg.StartBlock {
			return BackfillConfig{}, fmt.Errorf("config: BACKFILL_TO_BLOCK must be an integer no lower than PAWFUND_START_BLOCK")
		}
		cfg.ToBlock = to
	}

	if rawRange := strings.TrimSpace(getenv("BACKFILL_BLOCK_RANGE")); rawRange != "" {
		blockRange, err := strconv.ParseUint(rawRange, 10, 64)
		if err != nil || blockRange == 0 {
			return BackfillConfig{}, fmt.Errorf("config: BACKFILL_BLOCK_RANGE must be a positive integer")
		}
		cfg.BlockRange = blockRange
	}

	return cfg, nil
}
