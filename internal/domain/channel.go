package domain

// ChannelVendor is one vendor attached to a channel. Lower Priority is tried first.
type ChannelVendor struct {
	VendorCode string `json:"vendor_code"`
	Priority   int    `json:"priority"`
	Enabled    bool   `json:"enabled"`
}

// Channel is a payment channel (e.g. VA_BCA, QRIS) and its ordered vendor list.
type Channel struct {
	Code    string          `json:"code"`
	Name    string          `json:"name"`
	Enabled bool            `json:"enabled"`
	Vendors []ChannelVendor `json:"vendors"`
}
