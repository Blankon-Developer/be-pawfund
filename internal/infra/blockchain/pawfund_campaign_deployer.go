package blockchain

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/google/uuid"
)

const defaultDeploymentConfirmTimeout = 2 * time.Minute

// PawfundCampaignDeployerConfig configures campaign registration on the Pawfund contract.
type PawfundCampaignDeployerConfig struct {
	RPCURL         string
	PawfundAddress string
	PrivateKey     string
	ChainID        int
	ConfirmTimeout time.Duration
}

// PawfundCampaignDeployer registers campaigns with Pawfund.createCampaign using the operator key.
type PawfundCampaignDeployer struct {
	client         *ethclient.Client
	contractABI    abi.ABI
	pawfundAddress common.Address
	chainID        *big.Int
	privateKey     *ecdsa.PrivateKey
	confirmTimeout time.Duration
}

func NewPawfundCampaignDeployer(
	ctx context.Context,
	cfg PawfundCampaignDeployerConfig,
) (*PawfundCampaignDeployer, error) {
	rpcURL := strings.TrimSpace(cfg.RPCURL)
	if rpcURL == "" {
		return nil, fmt.Errorf("blockchain: pawfund deployer: rpc url is required")
	}
	pawfundRaw := strings.TrimSpace(cfg.PawfundAddress)
	if !common.IsHexAddress(pawfundRaw) {
		return nil, fmt.Errorf("blockchain: pawfund deployer: pawfund address is invalid")
	}
	if cfg.ChainID <= 0 {
		return nil, fmt.Errorf("blockchain: pawfund deployer: chain id must be positive")
	}
	privateKey, err := parsePrivateKey(cfg.PrivateKey)
	if err != nil {
		return nil, err
	}
	confirmTimeout := cfg.ConfirmTimeout
	if confirmTimeout <= 0 {
		confirmTimeout = defaultDeploymentConfirmTimeout
	}

	parsedABI, err := ParsePawfundABI()
	if err != nil {
		return nil, err
	}

	client, err := ethclient.DialContext(ctx, rpcURL)
	if err != nil {
		return nil, fmt.Errorf("blockchain: pawfund deployer: dial rpc: %w", err)
	}
	remoteChainID, err := client.ChainID(ctx)
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("blockchain: pawfund deployer: read rpc chain id: %w", err)
	}
	chainID := big.NewInt(int64(cfg.ChainID))
	if remoteChainID.Cmp(chainID) != 0 {
		client.Close()
		return nil, fmt.Errorf(
			"blockchain: pawfund deployer: rpc chain id %s does not match configured chain id %d",
			remoteChainID,
			cfg.ChainID,
		)
	}

	return &PawfundCampaignDeployer{
		client:         client,
		contractABI:    parsedABI,
		pawfundAddress: common.HexToAddress(pawfundRaw),
		chainID:        chainID,
		privateKey:     privateKey,
		confirmTimeout: confirmTimeout,
	}, nil
}

func (d *PawfundCampaignDeployer) DeployCampaign(
	ctx context.Context,
	params CampaignDeploymentParams,
) (CampaignDeploymentResult, error) {
	if d == nil || d.client == nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: deployer is required")
	}
	if err := ctx.Err(); err != nil {
		return CampaignDeploymentResult{}, err
	}

	calldata, err := packCreateCampaign(d.contractABI, params)
	if err != nil {
		return CampaignDeploymentResult{}, err
	}

	signer, err := bind.NewKeyedTransactorWithChainID(d.privateKey, d.chainID)
	if err != nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: transact signer: %w", err)
	}

	nonce, err := d.client.PendingNonceAt(ctx, signer.From)
	if err != nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: pending nonce: %w", err)
	}

	gasPrice, err := d.client.SuggestGasPrice(ctx)
	if err != nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: suggest gas price: %w", err)
	}

	gasLimit, err := d.client.EstimateGas(ctx, ethereum.CallMsg{
		From: signer.From,
		To:   &d.pawfundAddress,
		Data: calldata,
	})
	if err != nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: estimate gas: %w", err)
	}

	tx := types.NewTransaction(nonce, d.pawfundAddress, nil, gasLimit, gasPrice, calldata)
	signedTx, err := signer.Signer(signer.From, tx)
	if err != nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: sign transaction: %w", err)
	}
	if err := d.client.SendTransaction(ctx, signedTx); err != nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: send transaction: %w", err)
	}

	waitCtx, cancel := context.WithTimeout(ctx, d.confirmTimeout)
	defer cancel()

	receipt, err := bind.WaitMined(waitCtx, d.client, signedTx)
	if err != nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: wait mined: %w", err)
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: transaction reverted")
	}

	logIndex, err := findCampaignCreatedLog(d.contractABI, d.pawfundAddress, params.CampaignID, receipt.Logs)
	if err != nil {
		return CampaignDeploymentResult{}, err
	}

	header, err := d.client.HeaderByNumber(ctx, receipt.BlockNumber)
	if err != nil {
		return CampaignDeploymentResult{}, fmt.Errorf("blockchain: pawfund create campaign: load block header: %w", err)
	}

	return CampaignDeploymentResult{
		ContractAddress: d.pawfundAddress.Hex(),
		TxHash:          signedTx.Hash().Hex(),
		LogIndex:        logIndex,
		BlockNumber:     int(receipt.BlockNumber.Uint64()),
		EventCreatedAt:  time.Unix(int64(header.Time), 0).UTC(),
	}, nil
}

func (d *PawfundCampaignDeployer) Close() error {
	if d == nil || d.client == nil {
		return nil
	}
	d.client.Close()
	return nil
}

func packCreateCampaign(contractABI abi.ABI, params CampaignDeploymentParams) ([]byte, error) {
	if params.CampaignID == uuid.Nil {
		return nil, fmt.Errorf("blockchain: pawfund create campaign: campaign id is required")
	}
	if params.GoalAmount <= 0 {
		return nil, fmt.Errorf("blockchain: pawfund create campaign: goal amount must be positive")
	}
	fundraiserRaw := strings.TrimSpace(params.FundraiserWallet)
	if !common.IsHexAddress(fundraiserRaw) {
		return nil, fmt.Errorf("blockchain: pawfund create campaign: fundraiser wallet is invalid")
	}
	fundraiser := common.HexToAddress(fundraiserRaw)
	if fundraiser == (common.Address{}) {
		return nil, fmt.Errorf("blockchain: pawfund create campaign: fundraiser wallet is required")
	}
	endAt, err := campaignEndAt(params.EndAt)
	if err != nil {
		return nil, err
	}

	calldata, err := contractABI.Pack(
		pawfundCreateCampaignMethod,
		uuidToBytes16(params.CampaignID),
		fundraiser,
		big.NewInt(params.GoalAmount),
		endAt,
	)
	if err != nil {
		return nil, fmt.Errorf("blockchain: pawfund create campaign: pack calldata: %w", err)
	}
	return calldata, nil
}

func parsePrivateKey(privateKeyHex string) (*ecdsa.PrivateKey, error) {
	keyHex := strings.TrimPrefix(strings.TrimSpace(privateKeyHex), "0x")
	if keyHex == "" {
		return nil, fmt.Errorf("blockchain: pawfund deployer: private key is required")
	}
	key, err := crypto.HexToECDSA(keyHex)
	if err != nil {
		return nil, fmt.Errorf("blockchain: pawfund deployer: parse private key: %w", err)
	}
	return key, nil
}

func campaignEndAt(endAt time.Time) (*big.Int, error) {
	if endAt.IsZero() {
		return nil, fmt.Errorf("blockchain: pawfund create campaign: end time is required")
	}
	unix := endAt.UTC().Unix()
	if unix <= 0 {
		return nil, fmt.Errorf("blockchain: pawfund create campaign: end time must be positive")
	}
	return big.NewInt(unix), nil
}

// findCampaignCreatedLog returns the block log index of the CampaignCreated log for campaignID.
func findCampaignCreatedLog(
	contractABI abi.ABI,
	pawfundAddress common.Address,
	campaignID uuid.UUID,
	logs []*types.Log,
) (int, error) {
	event, ok := contractABI.Events[pawfundCampaignCreatedEvent]
	if !ok {
		return 0, fmt.Errorf("blockchain: pawfund create campaign: event %q is not in abi", pawfundCampaignCreatedEvent)
	}

	wantTopic := campaignIDTopic(campaignID)
	for _, log := range logs {
		if log == nil || log.Address != pawfundAddress {
			continue
		}
		if len(log.Topics) < 2 || log.Topics[0] != event.ID || log.Topics[1] != wantTopic {
			continue
		}
		return int(log.Index), nil
	}

	return 0, errors.New("blockchain: pawfund create campaign: campaign created log not found")
}
