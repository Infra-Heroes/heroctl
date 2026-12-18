package client

import (
	"context"
	"net/http"
)

const autoTopupPath = "/api/v1/billing/auto-topup"

// AutoTopup is the automatic top-up of the organisation's balance. Amounts are
// decimal strings, as the API charges them.
type AutoTopup struct {
	// Configured is false before the first setup; everything else is then empty.
	Configured bool `json:"configured"`
	Enabled    bool `json:"enabled"`
	// HasMandate says whether there is a payment method to charge.
	HasMandate    bool    `json:"has_mandate"`
	PaymentMethod string  `json:"payment_method"`
	AmountEUR     string  `json:"amount_eur"`
	ThresholdEUR  *string `json:"threshold_eur"`
	Schedule      string  `json:"schedule"` // none, weekly or monthly
	NextRunAt     *string `json:"next_run_at"`
	LastChargeAt  *string `json:"last_charge_at"`
	LastError     string  `json:"last_error"`
}

// AutoTopupSettings replaces amount, threshold, schedule and on/off as a whole.
type AutoTopupSettings struct {
	Enabled      bool    `json:"enabled"`
	AmountEUR    string  `json:"amount_eur"`
	ThresholdEUR *string `json:"threshold_eur"`
	Schedule     string  `json:"schedule"`
}

// GetAutoTopup returns the automatic top-up settings.
func (c *Client) GetAutoTopup(ctx context.Context) (*AutoTopup, error) {
	var out AutoTopup
	return &out, c.do(ctx, http.MethodGet, autoTopupPath, nil, &out)
}

// SetupAutoTopup opens the checkout of a first payment, which is credited like any
// top-up and leaves the payment method for the charges after it.
func (c *Client) SetupAutoTopup(ctx context.Context, amountEUR string) (*Checkout, error) {
	var out Checkout
	return &out, c.do(ctx, http.MethodPost, autoTopupPath+"/setup", map[string]string{"amount_eur": amountEUR}, &out)
}

// UpdateAutoTopup saves the settings.
func (c *Client) UpdateAutoTopup(ctx context.Context, s AutoTopupSettings) (*AutoTopup, error) {
	var out AutoTopup
	return &out, c.do(ctx, http.MethodPut, autoTopupPath, s, &out)
}

// DeleteAutoTopup switches the automatic top-up off and revokes the payment method.
func (c *Client) DeleteAutoTopup(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, autoTopupPath, nil, nil)
}
