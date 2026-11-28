-- +goose Up
-- raised_amount and donor_count mirror the running totals of the newest DonationReceived log
-- applied so far. Its position (block number, then log index) lets an older log that is delivered
-- late leave the totals untouched.
ALTER TABLE campaigns
  ADD COLUMN raised_block_number BIGINT,
  ADD COLUMN raised_log_index INTEGER,
  ADD CONSTRAINT campaigns_raised_position_check CHECK (
    (raised_block_number IS NULL) = (raised_log_index IS NULL)
  );

-- +goose Down
ALTER TABLE campaigns
  DROP CONSTRAINT IF EXISTS campaigns_raised_position_check,
  DROP COLUMN IF EXISTS raised_log_index,
  DROP COLUMN IF EXISTS raised_block_number;
