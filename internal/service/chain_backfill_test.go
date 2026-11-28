package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
)

type chainLogSourceStub struct {
	head     uint64
	failures map[uint64]int
	ranges   [][2]uint64
}

func (s *chainLogSourceStub) LatestBlockNumber(context.Context) (uint64, error) {
	return s.head, nil
}

func (s *chainLogSourceStub) FetchLogs(_ context.Context, from, to uint64) ([]domain.ChainLog, error) {
	s.ranges = append(s.ranges, [2]uint64{from, to})
	if s.failures[from] > 0 {
		s.failures[from]--
		return nil, errors.New("rate limited")
	}
	return []domain.ChainLog{{BlockNumber: int(from)}}, nil
}

type chainLogApplierStub struct {
	failAt  int
	batches [][]domain.ChainLog
}

func (s *chainLogApplierStub) ApplyLogs(_ context.Context, logs []domain.ChainLog) (ChainEventSummary, error) {
	s.batches = append(s.batches, logs)
	if s.failAt != 0 && logs[0].BlockNumber == s.failAt {
		return ChainEventSummary{Received: len(logs), Failed: len(logs)}, errors.New("database unavailable")
	}
	return ChainEventSummary{Received: len(logs), Applied: len(logs)}, nil
}

func TestChainBackfillRunChunksBlockRange(t *testing.T) {
	tests := []struct {
		name   string
		head   uint64
		blocks ChainBackfillRange
		want   [][2]uint64
	}{
		{
			name:   "explicit end block",
			blocks: ChainBackfillRange{StartBlock: 100, ToBlock: 550, BlockRange: 200},
			want:   [][2]uint64{{100, 299}, {300, 499}, {500, 550}},
		},
		{
			name:   "chain head",
			head:   499,
			blocks: ChainBackfillRange{StartBlock: 100, BlockRange: 200},
			want:   [][2]uint64{{100, 299}, {300, 499}},
		},
		{
			name:   "single block",
			blocks: ChainBackfillRange{StartBlock: 7, ToBlock: 7, BlockRange: 200},
			want:   [][2]uint64{{7, 7}},
		},
		{
			name:   "range ending at the largest block number",
			blocks: ChainBackfillRange{StartBlock: ^uint64(0) - 2, ToBlock: ^uint64(0), BlockRange: 2},
			want:   [][2]uint64{{^uint64(0) - 2, ^uint64(0) - 1}, {^uint64(0), ^uint64(0)}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := &chainLogSourceStub{head: tt.head}
			applier := &chainLogApplierStub{}
			summary, err := newTestChainBackfill(source, applier).Run(context.Background(), tt.blocks)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if !equalRanges(source.ranges, tt.want) {
				t.Fatalf("fetched ranges = %v, want %v", source.ranges, tt.want)
			}
			if summary.Received != len(tt.want) || summary.Applied != len(tt.want) || len(applier.batches) != len(tt.want) {
				t.Fatalf("summary = %+v, batches = %d", summary, len(applier.batches))
			}
		})
	}
}

func TestChainBackfillRunRetriesFetchFailures(t *testing.T) {
	source := &chainLogSourceStub{failures: map[uint64]int{300: 2}}
	applier := &chainLogApplierStub{}
	_, err := newTestChainBackfill(source, applier).Run(
		context.Background(),
		ChainBackfillRange{StartBlock: 100, ToBlock: 499, BlockRange: 200},
	)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	want := [][2]uint64{{100, 299}, {300, 499}, {300, 499}, {300, 499}}
	if !equalRanges(source.ranges, want) {
		t.Fatalf("fetched ranges = %v, want %v", source.ranges, want)
	}
}

func TestChainBackfillRunStopsWithResumeBlock(t *testing.T) {
	tests := []struct {
		name    string
		source  *chainLogSourceStub
		applier *chainLogApplierStub
		want    string
	}{
		{
			name:    "fetch keeps failing",
			source:  &chainLogSourceStub{failures: map[uint64]int{300: 5}},
			applier: &chainLogApplierStub{},
			want:    "resume from block 300): rate limited",
		},
		{
			name:    "apply fails",
			source:  &chainLogSourceStub{},
			applier: &chainLogApplierStub{failAt: 300},
			want:    "resume from block 300): database unavailable",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary, err := newTestChainBackfill(tt.source, tt.applier).Run(
				context.Background(),
				ChainBackfillRange{StartBlock: 100, ToBlock: 699, BlockRange: 200},
			)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Run() error = %v, want %q", err, tt.want)
			}
			if summary.Applied != 1 {
				t.Fatalf("summary = %+v, want the first chunk applied", summary)
			}
			for _, fetched := range tt.source.ranges {
				if fetched[0] > 300 {
					t.Fatalf("fetched %v after the failing chunk", fetched)
				}
			}
		})
	}
}

func TestChainBackfillRunRejectsInvalidRanges(t *testing.T) {
	tests := []struct {
		name   string
		head   uint64
		blocks ChainBackfillRange
	}{
		{"zero block range", 10, ChainBackfillRange{StartBlock: 1, ToBlock: 5}},
		{"start after chain head", 10, ChainBackfillRange{StartBlock: 11, BlockRange: 200}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := &chainLogSourceStub{head: tt.head}
			if _, err := newTestChainBackfill(source, &chainLogApplierStub{}).Run(context.Background(), tt.blocks); err == nil {
				t.Fatal("Run() error = nil")
			}
			if len(source.ranges) != 0 {
				t.Fatalf("fetched ranges = %v, want none", source.ranges)
			}
		})
	}
}

func newTestChainBackfill(source ChainLogSource, applier ChainLogApplier) *ChainBackfill {
	backfill := NewChainBackfill(source, applier, slog.New(slog.NewTextHandler(io.Discard, nil)))
	backfill.retryDelay = 0
	return backfill
}

func equalRanges(got, want [][2]uint64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
