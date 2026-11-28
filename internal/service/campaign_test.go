package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Blankon-Developer/be-pawfund/internal/domain"
	"github.com/Blankon-Developer/be-pawfund/internal/infra/storage"
	"github.com/Blankon-Developer/be-pawfund/internal/repository"
	"github.com/google/uuid"
)

const testCampaignChainID = 84532

type campaignDeploymentPublisherStub struct {
	tasks []CampaignDeploymentTask
	err   error
}

func (s *campaignDeploymentPublisherStub) PublishCampaignDeployment(_ context.Context, task CampaignDeploymentTask) error {
	s.tasks = append(s.tasks, task)
	return s.err
}

var publicCampaignID = uuid.MustParse("0198a123-4567-7abc-8123-456789abcdef")

type campaignRepositoryStub struct {
	created           domain.Campaign
	err               error
	calls             int
	wallet            string
	campaign          domain.Campaign
	minimumEndAt      time.Time
	listed            []domain.Campaign
	listTotal         int64
	listErr           error
	listCalls         int
	listWallet        string
	listOptions       domain.CampaignListOptions
	publicListed      []domain.PublicCampaignListItem
	publicListTotal   int64
	publicListErr     error
	publicListCalls   int
	publicListOptions domain.CampaignListOptions
	publicRetrieved   domain.PublicCampaignDetail
	publicFindErr     error
	publicFindCalls   int
	publicID          uuid.UUID
	publicDonors      []domain.PublicCampaignDonor
	publicDonorsTotal int64
	publicDonorsErr   error
	publicDonorCalls  int
	publicDonorOpts   domain.CampaignDonorListOptions
	retrieved         domain.Campaign
	findErr           error
	findCalls         int
	findWallet        string
	findID            uuid.UUID
}

func (s *campaignRepositoryStub) ListPublic(
	_ context.Context,
	options domain.CampaignListOptions,
) ([]domain.PublicCampaignListItem, int64, error) {
	s.publicListCalls++
	s.publicListOptions = options
	if s.publicListErr != nil {
		return nil, 0, s.publicListErr
	}
	return s.publicListed, s.publicListTotal, nil
}

func (s *campaignRepositoryStub) FindPublicByID(
	_ context.Context,
	campaignID uuid.UUID,
) (domain.PublicCampaignDetail, error) {
	s.publicFindCalls++
	s.publicID = campaignID
	if s.publicFindErr != nil {
		return domain.PublicCampaignDetail{}, s.publicFindErr
	}
	return s.publicRetrieved, nil
}

func (s *campaignRepositoryStub) ListPublicDonorsByCampaignID(
	_ context.Context,
	campaignID uuid.UUID,
	options domain.CampaignDonorListOptions,
) ([]domain.PublicCampaignDonor, int64, error) {
	s.publicDonorCalls++
	s.publicID = campaignID
	s.publicDonorOpts = options
	if s.publicDonorsErr != nil {
		return nil, 0, s.publicDonorsErr
	}
	return s.publicDonors, s.publicDonorsTotal, nil
}

func (s *campaignRepositoryStub) ListForFundraiser(
	_ context.Context,
	walletAddress string,
	options domain.CampaignListOptions,
) ([]domain.Campaign, int64, error) {
	s.listCalls++
	s.listWallet = walletAddress
	s.listOptions = options
	if s.listErr != nil {
		return nil, 0, s.listErr
	}
	return s.listed, s.listTotal, nil
}

func (s *campaignRepositoryStub) FindByIDForFundraiser(
	_ context.Context,
	walletAddress string,
	campaignID uuid.UUID,
) (domain.Campaign, error) {
	s.findCalls++
	s.findWallet = walletAddress
	s.findID = campaignID
	if s.findErr != nil {
		return domain.Campaign{}, s.findErr
	}
	return s.retrieved, nil
}

func (s *campaignRepositoryStub) CreatePending(
	_ context.Context,
	walletAddress string,
	campaign domain.Campaign,
	minimumEndAt time.Time,
) (domain.Campaign, error) {
	s.calls++
	s.wallet = walletAddress
	s.campaign = campaign
	s.minimumEndAt = minimumEndAt
	if s.err != nil {
		return domain.Campaign{}, s.err
	}
	if s.created.ID != uuid.Nil {
		return s.created, nil
	}
	campaign.CreatedAt = time.Date(2026, 8, 10, 4, 0, 0, 0, time.UTC)
	return campaign, nil
}

func (s *campaignRepositoryStub) FindByIDForDeployment(
	_ context.Context,
	_ uuid.UUID,
) (domain.Campaign, error) {
	return domain.Campaign{}, errors.New("campaign repository stub: FindByIDForDeployment is not configured")
}

func (s *campaignRepositoryStub) CompleteDeployment(
	_ context.Context,
	_ uuid.UUID,
	_ domain.BlockchainEvent,
	_ string,
) error {
	return errors.New("campaign repository stub: CompleteDeployment is not configured")
}

func TestCampaignServiceCreate(t *testing.T) {
	fixedNow := time.Date(2026, 8, 10, 4, 0, 0, 0, time.UTC)
	fixedID := uuid.MustParse("0198a123-4567-7abc-8123-456789abcdef")
	idFailure := errors.New("UUID source failed")
	repositoryFailure := errors.New("database unavailable")

	tests := []struct {
		name               string
		idError            error
		repositoryError    error
		wantError          error
		wantRepositoryCall bool
	}{
		{name: "creates a normalized pending campaign", wantRepositoryCall: true},
		{name: "maps missing fundraiser", repositoryError: repository.ErrCampaignFundraiserNotFound, wantError: ErrProfileNotFound, wantRepositoryCall: true},
		{name: "maps idempotency conflict", repositoryError: repository.ErrCampaignIdempotencyConflict, wantError: ErrCampaignIdempotencyConflict, wantRepositoryCall: true},
		{name: "maps end time rule", repositoryError: repository.ErrCampaignEndAtTooSoon, wantError: ErrCampaignEndAtTooSoon, wantRepositoryCall: true},
		{name: "wraps repository failure", repositoryError: repositoryFailure, wantError: repositoryFailure, wantRepositoryCall: true},
		{name: "wraps UUID failure", idError: idFailure, wantError: idFailure},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := &campaignRepositoryStub{err: test.repositoryError}
			publisher := &campaignDeploymentPublisherStub{}
			campaignService := NewCampaignService(repo, func() (uuid.UUID, error) {
				if test.idError != nil {
					return uuid.Nil, test.idError
				}
				return fixedID, nil
			}, nil, publisher, testCampaignChainID)
			campaignService.now = func() time.Time { return fixedNow }

			created, err := campaignService.Create(t.Context(), CreateCampaignInput{
				WalletAddress:    " 0xFundraiser ",
				IdempotencyKey:   " create-rescue-1 ",
				Title:            " Emergency Rescue ",
				ShortDescription: " Help rescued animals ",
				Story:            " A long rescue story. ",
				GoalAmount:       10_000_000_000,
				EndAt:            fixedNow.Add(30 * 24 * time.Hour),
				ImageObjectKey:   " tmp/campaigns/0198a123-4567-7abc-8123-456789abcdef.webp ",
				Country:          " Indonesia ",
				ZipCode:          " 10110 ",
			})

			if test.wantError != nil {
				if !errors.Is(err, test.wantError) {
					t.Fatalf("Create() error = %v, want %v", err, test.wantError)
				}
				if test.repositoryError != nil && !errors.Is(test.repositoryError, repository.ErrCampaignFundraiserNotFound) && !errors.Is(test.repositoryError, repository.ErrCampaignIdempotencyConflict) && !errors.Is(test.repositoryError, repository.ErrCampaignEndAtTooSoon) && !strings.Contains(err.Error(), "create pending campaign") {
					t.Errorf("Create() error lacks operation context: %v", err)
				}
			} else if err != nil {
				t.Fatalf("Create() unexpected error: %v", err)
			}
			if (repo.calls > 0) != test.wantRepositoryCall {
				t.Errorf("repository calls = %d, want called = %v", repo.calls, test.wantRepositoryCall)
			}
			if test.wantError == nil && len(publisher.tasks) != 1 {
				t.Errorf("deployment publishes = %d, want 1", len(publisher.tasks))
			}
			if test.wantError != nil && len(publisher.tasks) != 0 {
				t.Errorf("deployment publishes = %d, want 0", len(publisher.tasks))
			}
			if !test.wantRepositoryCall {
				return
			}
			if repo.wallet != "0xFundraiser" || repo.campaign.IdempotencyKey != "create-rescue-1" {
				t.Errorf("repository identity = %q/%q", repo.wallet, repo.campaign.IdempotencyKey)
			}
			if repo.campaign.ID != fixedID || repo.campaign.Title != "Emergency Rescue" || repo.campaign.ImageObjectKey != "campaigns/0198a123-4567-7abc-8123-456789abcdef.webp" {
				t.Errorf("repository campaign = %#v", repo.campaign)
			}
			if repo.campaign.Status != domain.CampaignStatusPending {
				t.Errorf("repository campaign status = %q", repo.campaign.Status)
			}
			if !repo.minimumEndAt.Equal(fixedNow.Add(CampaignDeploymentLeadTime)) {
				t.Errorf("minimum endAt = %v", repo.minimumEndAt)
			}
			if test.wantError == nil && created.ID != fixedID {
				t.Errorf("created campaign = %#v", created)
			}
		})
	}
}

func TestCampaignServiceCreateImageObjectKey(t *testing.T) {
	fixedNow := time.Date(2026, 8, 10, 4, 0, 0, 0, time.UTC)
	fixedID := uuid.MustParse("0198a123-4567-7abc-8123-456789abcdef")
	stagingKey := "tmp/campaigns/0198a123-4567-7abc-8123-456789abcdef.webp"
	canonicalKey := "campaigns/0198a123-4567-7abc-8123-456789abcdef.webp"

	publishFailure := errors.New("broker unavailable")
	tests := []struct {
		name               string
		imageObjectKey     string
		promoteError       error
		repositoryError    error
		publishError       error
		wantError          error
		wantPromote        bool
		wantDiscard        bool
		wantRepositoryCall bool
		wantPublish        bool
	}{
		{
			name:               "promotes staged campaign image before persist then discards staging",
			imageObjectKey:     stagingKey,
			wantPromote:        true,
			wantDiscard:        true,
			wantRepositoryCall: true,
			wantPublish:        true,
		},
		{
			name:           "rejects canonical campaign key",
			imageObjectKey: "campaigns/rescue.png",
			wantError:      ErrInvalidImageObjectKey,
		},
		{
			name:           "maps missing staged object",
			imageObjectKey: stagingKey,
			promoteError:   storage.ErrObjectNotFound,
			wantError:      ErrImageObjectNotFound,
			wantPromote:    true,
		},
		{
			name:               "keeps staging object when persist fails",
			imageObjectKey:     stagingKey,
			repositoryError:    repository.ErrCampaignEndAtTooSoon,
			wantError:          ErrCampaignEndAtTooSoon,
			wantPromote:        true,
			wantRepositoryCall: true,
		},
		{
			name:               "discards staging when deployment publish fails",
			imageObjectKey:     stagingKey,
			publishError:       publishFailure,
			wantError:          publishFailure,
			wantPromote:        true,
			wantDiscard:        true,
			wantRepositoryCall: true,
			wantPublish:        true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			promoter := &stubObjectPromoter{err: test.promoteError}
			repo := &campaignRepositoryStub{err: test.repositoryError}
			publisher := &campaignDeploymentPublisherStub{err: test.publishError}
			campaignService := NewCampaignService(repo, func() (uuid.UUID, error) {
				return fixedID, nil
			}, promoter, publisher, testCampaignChainID)
			campaignService.now = func() time.Time { return fixedNow }

			_, err := campaignService.Create(t.Context(), CreateCampaignInput{
				WalletAddress:    "0xFundraiser",
				IdempotencyKey:   "create-rescue-1",
				Title:            "Emergency Rescue",
				ShortDescription: "Help rescued animals",
				Story:            "A long rescue story.",
				GoalAmount:       1,
				EndAt:            fixedNow.Add(24 * time.Hour),
				ImageObjectKey:   test.imageObjectKey,
				Country:          "Indonesia",
				ZipCode:          "10110",
			})
			if test.wantError != nil {
				if !errors.Is(err, test.wantError) {
					t.Fatalf("Create() error = %v, want %v", err, test.wantError)
				}
			} else if err != nil {
				t.Fatalf("Create() unexpected error: %v", err)
			}
			if (promoter.calls > 0) != test.wantPromote {
				t.Errorf("promoter calls = %d, want called = %v", promoter.calls, test.wantPromote)
			}
			if (repo.calls > 0) != test.wantRepositoryCall {
				t.Errorf("repository calls = %d, want called = %v", repo.calls, test.wantRepositoryCall)
			}
			if (promoter.discardCalls > 0) != test.wantDiscard {
				t.Errorf("discard calls = %d, want called = %v", promoter.discardCalls, test.wantDiscard)
			}
			if test.wantDiscard && promoter.discardedKey != stagingKey {
				t.Errorf("discarded key = %q, want %q", promoter.discardedKey, stagingKey)
			}
			if test.wantRepositoryCall && repo.campaign.ImageObjectKey != canonicalKey {
				t.Errorf("persisted key = %q, want %q", repo.campaign.ImageObjectKey, canonicalKey)
			}
			if test.wantPublish != (len(publisher.tasks) == 1) {
				t.Errorf("deployment publishes = %d, want publish = %v", len(publisher.tasks), test.wantPublish)
			}
			if test.publishError != nil && (err == nil || !strings.Contains(err.Error(), "publish campaign deployment "+fixedID.String())) {
				t.Errorf("Create() error = %v, want publish context for %s", err, fixedID)
			}
		})
	}
}

func TestCampaignServiceListMyCampaigns(t *testing.T) {
	repositoryFailure := errors.New("database unavailable")
	status := domain.CampaignStatusActive

	tests := []struct {
		name            string
		repositoryError error
		wantError       error
	}{
		{name: "returns owned campaigns"},
		{name: "wraps repository failure", repositoryError: repositoryFailure, wantError: repositoryFailure},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := &campaignRepositoryStub{
				listed:    []domain.Campaign{{Title: "Emergency Rescue"}},
				listTotal: 47,
				listErr:   test.repositoryError,
			}
			campaignService := NewCampaignService(repo, nil, nil, nil, testCampaignChainID)
			options := domain.CampaignListOptions{
				Search:   " rescue ",
				Sort:     domain.CampaignListSortMostDonated,
				Status:   &status,
				Page:     2,
				PageSize: 25,
			}

			campaigns, total, err := campaignService.ListMyCampaigns(t.Context(), " 0xFundraiser ", options)

			if test.wantError != nil {
				if !errors.Is(err, test.wantError) {
					t.Fatalf("ListMyCampaigns() error = %v, want %v", err, test.wantError)
				}
				if !strings.Contains(err.Error(), "list fundraiser campaigns") {
					t.Errorf("ListMyCampaigns() error lacks operation context: %v", err)
				}
			} else if err != nil {
				t.Fatalf("ListMyCampaigns() unexpected error: %v", err)
			}
			if repo.listCalls != 1 || repo.listWallet != "0xFundraiser" || repo.listOptions.Search != "rescue" || repo.listOptions.Sort != domain.CampaignListSortMostDonated || repo.listOptions.Status == nil || *repo.listOptions.Status != domain.CampaignStatusActive || repo.listOptions.Page != 2 || repo.listOptions.PageSize != 25 {
				t.Errorf("repository input = calls:%d wallet:%q options:%#v", repo.listCalls, repo.listWallet, repo.listOptions)
			}
			if test.wantError == nil && (len(campaigns) != 1 || campaigns[0].Title != "Emergency Rescue" || total != 47) {
				t.Errorf("campaigns = %#v total = %d", campaigns, total)
			}
		})
	}
}

func TestCampaignServiceListPublicCampaigns(t *testing.T) {
	repositoryFailure := errors.New("database unavailable")

	tests := []struct {
		name            string
		repositoryError error
		wantError       error
	}{
		{name: "returns public campaigns"},
		{name: "wraps repository failure", repositoryError: repositoryFailure, wantError: repositoryFailure},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := &campaignRepositoryStub{
				publicListed:    []domain.PublicCampaignListItem{{Campaign: domain.Campaign{Title: "Emergency Rescue"}}},
				publicListTotal: 47,
				publicListErr:   test.repositoryError,
			}
			campaignService := NewCampaignService(repo, nil, nil, nil, testCampaignChainID)
			options := domain.CampaignListOptions{
				Search:   " rescue ",
				Sort:     domain.CampaignListSortRandom,
				Page:     2,
				PageSize: 25,
			}

			campaigns, total, err := campaignService.ListPublicCampaigns(t.Context(), options)

			if test.wantError != nil {
				if !errors.Is(err, test.wantError) {
					t.Fatalf("ListPublicCampaigns() error = %v, want %v", err, test.wantError)
				}
				if !strings.Contains(err.Error(), "list public campaigns") {
					t.Errorf("ListPublicCampaigns() error lacks operation context: %v", err)
				}
			} else if err != nil {
				t.Fatalf("ListPublicCampaigns() unexpected error: %v", err)
			}
			if repo.publicListCalls != 1 || repo.publicListOptions.Search != "rescue" || repo.publicListOptions.Sort != domain.CampaignListSortRandom || repo.publicListOptions.Page != 2 || repo.publicListOptions.PageSize != 25 {
				t.Errorf("repository input = calls:%d options:%#v", repo.publicListCalls, repo.publicListOptions)
			}
			if test.wantError == nil && (len(campaigns) != 1 || campaigns[0].Title != "Emergency Rescue" || total != 47) {
				t.Errorf("campaigns = %#v total = %d", campaigns, total)
			}
		})
	}
}

func TestCampaignServiceGetPublicCampaignDetail(t *testing.T) {
	repositoryFailure := errors.New("database unavailable")

	tests := []struct {
		name            string
		repositoryError error
		wantError       error
	}{
		{name: "returns the public campaign"},
		{name: "maps campaign not found", repositoryError: repository.ErrCampaignNotFound, wantError: ErrCampaignNotFound},
		{name: "wraps repository failure", repositoryError: repositoryFailure, wantError: repositoryFailure},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := &campaignRepositoryStub{
				publicRetrieved: domain.PublicCampaignDetail{Campaign: domain.Campaign{Title: "Emergency Rescue"}},
				publicFindErr:   test.repositoryError,
			}
			campaignService := NewCampaignService(repo, nil, nil, nil, testCampaignChainID)

			campaign, err := campaignService.GetPublicCampaignDetail(t.Context(), publicCampaignID)

			if test.wantError != nil {
				if !errors.Is(err, test.wantError) {
					t.Fatalf("GetPublicCampaignDetail() error = %v, want %v", err, test.wantError)
				}
				if test.repositoryError == repositoryFailure && !strings.Contains(err.Error(), "get public campaign detail") {
					t.Errorf("GetPublicCampaignDetail() error lacks operation context: %v", err)
				}
			} else if err != nil {
				t.Fatalf("GetPublicCampaignDetail() unexpected error: %v", err)
			}
			if repo.publicFindCalls != 1 || repo.publicID != publicCampaignID {
				t.Errorf("repository input = calls:%d id:%s", repo.publicFindCalls, repo.publicID)
			}
			if test.wantError == nil && campaign.Title != "Emergency Rescue" {
				t.Errorf("campaign = %#v", campaign)
			}
		})
	}
}

func TestCampaignServiceListPublicCampaignDonors(t *testing.T) {
	repositoryFailure := errors.New("database unavailable")

	tests := []struct {
		name            string
		repositoryError error
		wantError       error
	}{
		{name: "returns public campaign donors"},
		{name: "maps campaign not found", repositoryError: repository.ErrCampaignNotFound, wantError: ErrCampaignNotFound},
		{name: "wraps repository failure", repositoryError: repositoryFailure, wantError: repositoryFailure},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := &campaignRepositoryStub{
				publicDonors:      []domain.PublicCampaignDonor{{WalletAddress: "0xDonor", Amount: 100}},
				publicDonorsTotal: 47,
				publicDonorsErr:   test.repositoryError,
			}
			campaignService := NewCampaignService(repo, nil, nil, nil, testCampaignChainID)
			options := domain.CampaignDonorListOptions{Sort: domain.CampaignDonorListSortTop, Page: 2, PageSize: 25}

			donors, total, err := campaignService.ListPublicCampaignDonors(t.Context(), publicCampaignID, options)

			if test.wantError != nil {
				if !errors.Is(err, test.wantError) {
					t.Fatalf("ListPublicCampaignDonors() error = %v, want %v", err, test.wantError)
				}
				if test.repositoryError == repositoryFailure && !strings.Contains(err.Error(), "list public campaign donors") {
					t.Errorf("ListPublicCampaignDonors() error lacks operation context: %v", err)
				}
			} else if err != nil {
				t.Fatalf("ListPublicCampaignDonors() unexpected error: %v", err)
			}
			if repo.publicDonorCalls != 1 || repo.publicID != publicCampaignID || repo.publicDonorOpts != options {
				t.Errorf("repository input = calls:%d id:%s options:%#v", repo.publicDonorCalls, repo.publicID, repo.publicDonorOpts)
			}
			if test.wantError == nil && (len(donors) != 1 || donors[0].WalletAddress != "0xDonor" || total != 47) {
				t.Errorf("donors = %#v total = %d", donors, total)
			}
		})
	}
}

func TestCampaignServiceGetMyCampaignDetail(t *testing.T) {
	campaignID := uuid.MustParse("0198a123-4567-7abc-8123-456789abcdef")
	repositoryFailure := errors.New("database unavailable")

	tests := []struct {
		name            string
		repositoryError error
		wantError       error
	}{
		{name: "returns the owned campaign"},
		{name: "maps campaign not found", repositoryError: repository.ErrCampaignNotFound, wantError: ErrCampaignNotFound},
		{name: "wraps repository failure", repositoryError: repositoryFailure, wantError: repositoryFailure},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := &campaignRepositoryStub{
				retrieved: domain.Campaign{ID: campaignID, Title: "Emergency Rescue"},
				findErr:   test.repositoryError,
			}
			campaignService := NewCampaignService(repo, nil, nil, nil, testCampaignChainID)

			campaign, err := campaignService.GetMyCampaignDetail(t.Context(), " 0xFundraiser ", campaignID)

			if test.wantError != nil {
				if !errors.Is(err, test.wantError) {
					t.Fatalf("GetMyCampaignDetail() error = %v, want %v", err, test.wantError)
				}
				if test.repositoryError == repositoryFailure && !strings.Contains(err.Error(), "get fundraiser campaign detail") {
					t.Errorf("GetMyCampaignDetail() error lacks operation context: %v", err)
				}
			} else if err != nil {
				t.Fatalf("GetMyCampaignDetail() unexpected error: %v", err)
			}
			if repo.findCalls != 1 || repo.findWallet != "0xFundraiser" || repo.findID != campaignID {
				t.Errorf("repository input = calls:%d wallet:%q campaign:%s", repo.findCalls, repo.findWallet, repo.findID)
			}
			if test.wantError == nil && campaign.ID != campaignID {
				t.Errorf("campaign = %#v", campaign)
			}
		})
	}
}

func TestCampaignServiceNormalizesEndAtToPostgresPrecision(t *testing.T) {
	repo := &campaignRepositoryStub{}
	campaignService := NewCampaignService(repo, func() (uuid.UUID, error) { return uuid.New(), nil }, nil, &campaignDeploymentPublisherStub{}, testCampaignChainID)
	fixedNow := time.Date(2026, 8, 10, 4, 0, 0, 123456789, time.UTC)
	campaignService.now = func() time.Time { return fixedNow }
	inputEndAt := fixedNow.Add(24 * time.Hour)

	_, err := campaignService.Create(t.Context(), CreateCampaignInput{
		WalletAddress:    "0xFundraiser",
		IdempotencyKey:   "timestamp-precision",
		Title:            "Emergency Rescue",
		ShortDescription: "Help rescued animals",
		Story:            "A long rescue story.",
		GoalAmount:       1,
		EndAt:            inputEndAt,
		ImageObjectKey:   "tmp/campaigns/0198a123-4567-7abc-8123-456789abcdef.webp",
		Country:          "Indonesia",
		ZipCode:          "10110",
	})
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	want := inputEndAt.Truncate(time.Microsecond)
	if !repo.campaign.EndAt.Equal(want) || repo.campaign.EndAt.Nanosecond()%1000 != 0 {
		t.Errorf("normalized endAt = %v, want %v", repo.campaign.EndAt, want)
	}
}

func TestCampaignServiceCreatePublishesStoredCampaign(t *testing.T) {
	campaignID := uuid.MustParse("0198a123-4567-7abc-8123-456789abcdef")
	fundraiserID := uuid.MustParse("0198b123-4567-7abc-8123-456789abcdef")
	endAt := time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC)
	contractAddress := "0xCampaign"
	blankContract := "  "

	tests := []struct {
		name        string
		status      domain.CampaignStatus
		contract    *string
		wantPublish bool
	}{
		{name: "publishes a pending campaign without a contract", status: domain.CampaignStatusPending, wantPublish: true},
		{name: "publishes a pending campaign with a blank contract", status: domain.CampaignStatusPending, contract: &blankContract, wantPublish: true},
		{name: "skips a pending campaign that already has a contract", status: domain.CampaignStatusPending, contract: &contractAddress},
		{name: "skips an active campaign", status: domain.CampaignStatusActive},
		{name: "skips a failed campaign", status: domain.CampaignStatusFailed},
		{name: "skips a completed campaign", status: domain.CampaignStatusCompleted},
		{name: "skips a cancelled campaign", status: domain.CampaignStatusCancelled},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := &campaignRepositoryStub{created: domain.Campaign{
				ID:              campaignID,
				FundraiserID:    fundraiserID,
				GoalAmount:      10_000_000_000,
				EndAt:           endAt,
				Status:          test.status,
				ContractAddress: test.contract,
			}}
			publisher := &campaignDeploymentPublisherStub{}
			campaignService := NewCampaignService(repo, func() (uuid.UUID, error) {
				return uuid.MustParse("0198c123-4567-7abc-8123-456789abcdef"), nil
			}, nil, publisher, testCampaignChainID)

			created, err := campaignService.Create(t.Context(), CreateCampaignInput{
				WalletAddress:    " 0xFundraiserChecksum ",
				IdempotencyKey:   "create-rescue-1",
				Title:            "Emergency Rescue",
				ShortDescription: "Help rescued animals",
				Story:            "A long rescue story.",
				GoalAmount:       1,
				EndAt:            endAt.Add(time.Hour),
				ImageObjectKey:   "tmp/campaigns/0198a123-4567-7abc-8123-456789abcdef.webp",
				Country:          "Indonesia",
				ZipCode:          "10110",
			})
			if err != nil {
				t.Fatalf("Create() unexpected error: %v", err)
			}
			if created.ID != campaignID {
				t.Fatalf("created ID = %s, want stored campaign", created.ID)
			}
			if !test.wantPublish {
				if len(publisher.tasks) != 0 {
					t.Fatalf("deployment publishes = %d, want 0", len(publisher.tasks))
				}
				return
			}
			if len(publisher.tasks) != 1 {
				t.Fatalf("deployment publishes = %d, want 1", len(publisher.tasks))
			}
			task := publisher.tasks[0]
			if task.CampaignID != campaignID || task.FundraiserID != fundraiserID || task.FundraiserWallet != "0xFundraiserChecksum" || task.GoalAmount != 10_000_000_000 || !task.EndAt.Equal(endAt) || task.ChainID != testCampaignChainID {
				t.Fatalf("task = %#v", task)
			}
		})
	}
}

func TestCampaignServiceCreatePublishRequiresPublisherAndChain(t *testing.T) {
	campaignID := uuid.MustParse("0198a123-4567-7abc-8123-456789abcdef")
	stored := domain.Campaign{
		ID:         campaignID,
		Status:     domain.CampaignStatusPending,
		GoalAmount: 1,
		EndAt:      time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC),
	}
	input := CreateCampaignInput{
		WalletAddress:    "0xFundraiser",
		IdempotencyKey:   "create-rescue-1",
		Title:            "Emergency Rescue",
		ShortDescription: "Help rescued animals",
		Story:            "A long rescue story.",
		GoalAmount:       1,
		EndAt:            stored.EndAt,
		ImageObjectKey:   "tmp/campaigns/0198a123-4567-7abc-8123-456789abcdef.webp",
		Country:          "Indonesia",
		ZipCode:          "10110",
	}
	generateID := func() (uuid.UUID, error) { return campaignID, nil }

	publisher := &campaignDeploymentPublisherStub{}
	missingPublisher := NewCampaignService(&campaignRepositoryStub{created: stored}, generateID, nil, nil, testCampaignChainID)
	_, err := missingPublisher.Create(t.Context(), input)
	if err == nil || !strings.Contains(err.Error(), "publisher is required") || !strings.Contains(err.Error(), campaignID.String()) {
		t.Fatalf("Create() error = %v, want missing publisher", err)
	}

	missingChain := NewCampaignService(&campaignRepositoryStub{created: stored}, generateID, nil, publisher, 0)
	_, err = missingChain.Create(t.Context(), input)
	if err == nil || !strings.Contains(err.Error(), "chain ID is required") {
		t.Fatalf("Create() error = %v, want missing chain ID", err)
	}
	if len(publisher.tasks) != 0 {
		t.Fatalf("deployment publishes = %d, want 0", len(publisher.tasks))
	}
}
