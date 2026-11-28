// Package blockchain provides EVM adapters for the Pawfund contract.
//
// Every campaign lives in one Pawfund contract (sc-pawfund-monolith) and is keyed by the backend
// campaign UUID encoded as bytes16. The embedded ABI covers createCampaign(bytes16,address,uint256,uint256)
// and the campaign events (CampaignCreated, DonationReceived, Withdrawal, CampaignCancelled, RefundClaimed),
// whose indexed bytes16 campaignId topic is left-aligned.
package blockchain
