package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSupplierModelDetailsUseProviderOnlyWalletWithoutOverridingChannel(t *testing.T) {
	costs := []supplierPeriodCostRow{
		{Kind: "private", Model: "luna", WalletID: "wallet-a", CostCny: "0.19"},
		{Kind: "judge", Model: "luna", ChannelID: "unbound", WalletID: "wallet-a", CostCny: "0.07"},
	}
	rows := aggregateSupplierModels(supplierInventory{}, "wallet-a", nil, costs)
	require.Len(t, rows, 1)
	assert.Equal(t, "luna", rows[0].Model)
	assert.Equal(t, "0.19", rows[0].Cost.String())
}
