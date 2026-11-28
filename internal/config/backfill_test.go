package config

import (
	"strings"
	"testing"
)

func TestLoadBackfill(t *testing.T) {
	validEnvironment := map[string]string{
		"DATABASE_URL":        "postgres://test",
		"CHAIN_RPC_URL":       "https://sepolia.base.org",
		"PAWFUND_ADDRESS":     "0x64bD5192cB735CB25C082Db33730691E428fb9AB",
		"PAWFUND_START_BLOCK": "31000000",
	}

	tests := []struct {
		name        string
		environment map[string]string
		want        BackfillConfig
		wantErr     string
	}{
		{
			name:        "uses defaults",
			environment: validEnvironment,
			want: BackfillConfig{
				DatabaseURL:    "postgres://test",
				ChainRPCURL:    "https://sepolia.base.org",
				PawfundAddress: "0x64bD5192cB735CB25C082Db33730691E428fb9AB",
				StartBlock:     31_000_000,
				BlockRange:     defaultBackfillBlockRange,
			},
		},
		{
			name: "reads an end block and block range",
			environment: mergeEnvironment(validEnvironment, map[string]string{
				"BACKFILL_TO_BLOCK":    " 31000500 ",
				"BACKFILL_BLOCK_RANGE": "50",
			}),
			want: BackfillConfig{
				DatabaseURL:    "postgres://test",
				ChainRPCURL:    "https://sepolia.base.org",
				PawfundAddress: "0x64bD5192cB735CB25C082Db33730691E428fb9AB",
				StartBlock:     31_000_000,
				ToBlock:        31_000_500,
				BlockRange:     50,
			},
		},
		{
			name:        "requires the database URL",
			environment: mergeEnvironment(validEnvironment, map[string]string{"DATABASE_URL": ""}),
			wantErr:     "DATABASE_URL is required",
		},
		{
			name:        "requires the RPC URL",
			environment: mergeEnvironment(validEnvironment, map[string]string{"CHAIN_RPC_URL": ""}),
			wantErr:     "CHAIN_RPC_URL is required",
		},
		{
			name:        "requires the Pawfund address",
			environment: mergeEnvironment(validEnvironment, map[string]string{"PAWFUND_ADDRESS": ""}),
			wantErr:     "PAWFUND_ADDRESS is required",
		},
		{
			name:        "rejects an invalid Pawfund address",
			environment: mergeEnvironment(validEnvironment, map[string]string{"PAWFUND_ADDRESS": "pawfund"}),
			wantErr:     "PAWFUND_ADDRESS must be a 0x-prefixed 20-byte hex address",
		},
		{
			name:        "requires the start block",
			environment: mergeEnvironment(validEnvironment, map[string]string{"PAWFUND_START_BLOCK": ""}),
			wantErr:     "PAWFUND_START_BLOCK is required",
		},
		{
			name:        "rejects a negative start block",
			environment: mergeEnvironment(validEnvironment, map[string]string{"PAWFUND_START_BLOCK": "-1"}),
			wantErr:     "PAWFUND_START_BLOCK must be a non-negative integer",
		},
		{
			name:        "rejects an end block before the start block",
			environment: mergeEnvironment(validEnvironment, map[string]string{"BACKFILL_TO_BLOCK": "30999999"}),
			wantErr:     "BACKFILL_TO_BLOCK must be an integer no lower than PAWFUND_START_BLOCK",
		},
		{
			name:        "rejects a zero block range",
			environment: mergeEnvironment(validEnvironment, map[string]string{"BACKFILL_BLOCK_RANGE": "0"}),
			wantErr:     "BACKFILL_BLOCK_RANGE must be a positive integer",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := loadBackfill(func(key string) string { return test.environment[key] })
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("loadBackfill() error = %v, want error containing %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadBackfill() unexpected error: %v", err)
			}
			if cfg != test.want {
				t.Fatalf("loadBackfill() = %+v, want %+v", cfg, test.want)
			}
		})
	}
}
