package service

import (
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// UsageCurrency is the currency the API reports costs in and its rate per
// USD, following the site's quota display setting. Token display has no
// currency, so it reports USD.
func UsageCurrency() (string, float64) {
	switch operation_setting.GetQuotaDisplayType() {
	case operation_setting.QuotaDisplayTypeCNY:
		return "CNY", operation_setting.USDExchangeRate
	case operation_setting.QuotaDisplayTypeCustom:
		return operation_setting.GetCurrencySymbol(), operation_setting.GetUsdToCurrencyRate(operation_setting.USDExchangeRate)
	default:
		return "USD", 1
	}
}

// QuotaCost converts quota to the usage currency, rounded to 6 decimals.
// Quota stays the authoritative amount; the cost is for display.
func QuotaCost(quota int64, rate float64) float64 {
	if common.QuotaPerUnit <= 0 {
		return 0
	}
	return math.Round(float64(quota)/common.QuotaPerUnit*rate*1e6) / 1e6
}

// BuildTaskBilling describes what a task currently costs its owner.
func BuildTaskBilling(task *model.Task) dto.TaskBilling {
	currency, rate := UsageCurrency()
	status := dto.TaskBillingPrecharged
	switch task.Status {
	case model.TaskStatusSuccess:
		status = dto.TaskBillingSettled
	case model.TaskStatusFailure:
		// RefundTaskQuota clears the quota once the funding source is refunded.
		status = dto.TaskBillingRefunded
		if task.Quota != 0 {
			status = dto.TaskBillingRefundPending
		}
	}
	funding := task.PrivateData.BillingSource
	if funding == "" {
		funding = "wallet"
	}
	return dto.TaskBilling{
		Status:        status,
		Cost:          QuotaCost(int64(task.Quota), rate),
		Currency:      currency,
		Quota:         task.Quota,
		QuotaPerUnit:  common.QuotaPerUnit,
		ExchangeRate:  rate,
		FundingSource: funding,
	}
}
