-- +goose Up
-- RefundClaimed pays out a donor's whole balance for a campaign in one log, so a refund belongs to
-- the campaign and donor address rather than to a single donation.
ALTER TABLE refunds
  ADD COLUMN campaign_id UUID REFERENCES campaigns(id),
  ADD COLUMN donor_address VARCHAR(255);

UPDATE refunds r
SET campaign_id = d.campaign_id, donor_address = d.donor_address
FROM donations d
WHERE d.id = r.donation_id;

ALTER TABLE refunds
  ALTER COLUMN campaign_id SET NOT NULL,
  ALTER COLUMN donor_address SET NOT NULL,
  ADD CONSTRAINT refunds_donor_address_check CHECK (BTRIM(donor_address) <> ''),
  DROP COLUMN donation_id;

CREATE INDEX refunds_campaign_id_idx ON refunds(campaign_id);

-- +goose Down
-- Points each refund back at one of the donor's donations; fails if a refund has none.
ALTER TABLE refunds ADD COLUMN donation_id UUID REFERENCES donations(id);

UPDATE refunds r
SET donation_id = (
  SELECT d.id
  FROM donations d
  WHERE d.campaign_id = r.campaign_id
    AND LOWER(d.donor_address) = LOWER(r.donor_address)
  ORDER BY d.id
  LIMIT 1
);

DROP INDEX IF EXISTS refunds_campaign_id_idx;

ALTER TABLE refunds
  ALTER COLUMN donation_id SET NOT NULL,
  ADD CONSTRAINT refunds_donation_id_key UNIQUE (donation_id),
  DROP CONSTRAINT IF EXISTS refunds_donor_address_check,
  DROP COLUMN donor_address,
  DROP COLUMN campaign_id;
