package dto

// Task billing status values returned in TaskBilling.Status.
const (
	// TaskBillingPrecharged means the task is still running and Quota is the
	// amount reserved at submission; it may still be settled or refunded.
	TaskBillingPrecharged = "precharged"
	// TaskBillingSettled means the task succeeded and Quota is final.
	TaskBillingSettled = "settled"
	// TaskBillingRefunded means the task failed and nothing is charged.
	TaskBillingRefunded = "refunded"
	// TaskBillingRefundPending means the task failed but its quota has not
	// been returned yet; the refund is retried or reconciled later.
	TaskBillingRefundPending = "refund_pending"
)

// TaskBilling is the charge of one async task as seen by the API caller.
// Quota is authoritative; Cost is Quota converted to the site currency.
type TaskBilling struct {
	Status        string  `json:"status"`
	Cost          float64 `json:"cost"`
	Currency      string  `json:"currency"`
	Quota         int     `json:"quota"`
	QuotaPerUnit  float64 `json:"quota_per_unit"`
	ExchangeRate  float64 `json:"exchange_rate"`
	FundingSource string  `json:"funding_source"`
}

// UsageMetrics are the totals of one usage bucket. Quotas are summed as
// integers; costs are derived from them.
type UsageMetrics struct {
	NetCost          float64 `json:"net_cost"`
	GrossCost        float64 `json:"gross_cost"`
	RefundedCost     float64 `json:"refunded_cost"`
	NetQuota         int64   `json:"net_quota"`
	GrossQuota       int64   `json:"gross_quota"`
	RefundedQuota    int64   `json:"refunded_quota"`
	ChargeCount      int64   `json:"charge_count"`
	RefundCount      int64   `json:"refund_count"`
	ErrorCount       int64   `json:"error_count"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
}

type UsageBreakdownItem struct {
	Model    string `json:"model,omitempty"`
	Date     string `json:"date,omitempty"`
	DayStart int64  `json:"day_start,omitempty"`
	UsageMetrics
}

type UsageBalance struct {
	TokenRemainingQuota *int     `json:"token_remaining_quota,omitempty"`
	TokenRemainingCost  *float64 `json:"token_remaining_cost,omitempty"`
	TokenUnlimited      bool     `json:"token_unlimited"`
	UserRemainingQuota  *int     `json:"user_remaining_quota,omitempty"`
	UserRemainingCost   *float64 `json:"user_remaining_cost,omitempty"`
}

type UsageSummaryResponse struct {
	Object            string               `json:"object"`
	Scope             string               `json:"scope"`
	TokenName         string               `json:"token_name,omitempty"`
	StartTime         int64                `json:"start_time"`
	EndTime           int64                `json:"end_time"`
	AsOf              int64                `json:"as_of"`
	DataAvailableFrom int64                `json:"data_available_from"`
	DataComplete      bool                 `json:"data_complete"`
	GroupBy           string               `json:"group_by"`
	UtcOffset         string               `json:"utc_offset,omitempty"`
	Currency          string               `json:"currency"`
	ExchangeRate      float64              `json:"exchange_rate"`
	QuotaPerUnit      float64              `json:"quota_per_unit"`
	Summary           UsageMetrics         `json:"summary"`
	Balance           UsageBalance         `json:"balance"`
	Breakdown         []UsageBreakdownItem `json:"breakdown"`
}

type UsageRecord struct {
	CreatedAt        int64   `json:"created_at"`
	Type             string  `json:"type"`
	Model            string  `json:"model"`
	Group            string  `json:"group"`
	TokenName        string  `json:"token_name,omitempty"`
	Quota            int     `json:"quota"`
	Cost             float64 `json:"cost"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	UseTime          int     `json:"use_time"`
	IsStream         bool    `json:"is_stream"`
	RequestId        string  `json:"request_id,omitempty"`
	TaskId           string  `json:"task_id,omitempty"`
}

type UsageRecordsResponse struct {
	Object            string        `json:"object"`
	Scope             string        `json:"scope"`
	StartTime         int64         `json:"start_time"`
	EndTime           int64         `json:"end_time"`
	AsOf              int64         `json:"as_of"`
	DataAvailableFrom int64         `json:"data_available_from"`
	DataComplete      bool          `json:"data_complete"`
	Currency          string        `json:"currency"`
	ExchangeRate      float64       `json:"exchange_rate"`
	QuotaPerUnit      float64       `json:"quota_per_unit"`
	Data              []UsageRecord `json:"data"`
	HasMore           bool          `json:"has_more"`
	NextCursor        string        `json:"next_cursor,omitempty"`
}
