-- +goose Up
-- Every campaign now lives in the single Pawfund contract, so campaigns share
-- contract_address and are identified by id (the on-chain bytes16 campaignId).
ALTER TABLE campaigns DROP CONSTRAINT IF EXISTS campaigns_contract_address_key;

-- +goose Down
-- Fails if several campaigns already share a contract address.
ALTER TABLE campaigns ADD CONSTRAINT campaigns_contract_address_key UNIQUE (contract_address);
