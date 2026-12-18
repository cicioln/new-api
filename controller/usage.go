package controller

import (
	"cmp"
	"context"
	"encoding/base64"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const (
	usageMaxRangeSeconds    = 92 * 86400
	usageQueryTimeout       = 20 * time.Second
	usageDefaultUtcOffset   = 8 * 3600
	usageRecordsDefaultSize = 50
	usageRecordsMaxSize     = 100
	usageMaxFilterValues    = 50
)

// usageRequest is the parsed common part of the /v1/usage requests.
type usageRequest struct {
	token *model.Token
	scope string
	query model.UsageQuery
	asOf  int64
}

func usageError(c *gin.Context, status int, code string, key string, args ...map[string]any) {
	errType := "invalid_request_error"
	switch {
	case status == http.StatusForbidden:
		errType = "permission_error"
	case status >= http.StatusInternalServerError:
		errType = "server_error"
	}
	c.JSON(status, gin.H{
		"error": gin.H{
			"message": i18n.T(c, key, args...),
			"type":    errType,
			"code":    code,
		},
	})
}

// usageQueryValue reads a query parameter, restoring a "+" that an unencoded
// query string turned into a space (as in "+08:00").
func usageQueryValue(c *gin.Context, name string) string {
	return strings.ReplaceAll(strings.TrimSpace(c.Query(name)), " ", "+")
}

func parseUsageTime(value string) (int64, bool) {
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		// Reject millisecond timestamps instead of reading them as far-future seconds.
		return seconds, seconds > 0 && seconds < 1e11
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return 0, false
	}
	return t.Unix(), t.Unix() > 0
}

// parseUsageRequest validates the token, scope, time range, and filters
// shared by the summary and records endpoints. It writes the error response
// and returns false when the request is invalid.
func parseUsageRequest(c *gin.Context) (*usageRequest, bool) {
	token, err := model.GetTokenByKey(c.GetString("token_key"), false)
	if err != nil || token.Id != c.GetInt("token_id") {
		usageError(c, http.StatusInternalServerError, "usage_query_failed", i18n.MsgUsageQueryFailed)
		return nil, false
	}

	req := &usageRequest{token: token, scope: "token", asOf: common.GetTimestamp()}
	switch scope := c.DefaultQuery("scope", "token"); scope {
	case "token":
		req.query.TokenId = token.Id
	case "account":
		if !token.AllowAccountUsageQuery {
			usageError(c, http.StatusForbidden, "account_scope_forbidden", i18n.MsgUsageAccountScopeForbidden)
			return nil, false
		}
		req.scope = scope
	default:
		usageError(c, http.StatusBadRequest, "invalid_parameter", i18n.MsgUsageInvalidParam, map[string]any{"Name": "scope"})
		return nil, false
	}
	req.query.UserId = token.UserId

	for _, field := range []struct {
		name   string
		target *int64
	}{
		{"start_time", &req.query.Start},
		{"end_time", &req.query.End},
	} {
		value, ok := parseUsageTime(usageQueryValue(c, field.name))
		if !ok {
			usageError(c, http.StatusBadRequest, "invalid_time", i18n.MsgUsageInvalidTime, map[string]any{"Name": field.name})
			return nil, false
		}
		*field.target = value
	}
	if req.query.End <= req.query.Start {
		usageError(c, http.StatusBadRequest, "invalid_time_range", i18n.MsgUsageInvalidRange)
		return nil, false
	}
	if req.query.End-req.query.Start > usageMaxRangeSeconds {
		usageError(c, http.StatusBadRequest, "time_range_too_long", i18n.MsgUsageRangeTooLong, map[string]any{"Days": usageMaxRangeSeconds / 86400})
		return nil, false
	}
	models, ok := usageFilterValues(c, "model", 255)
	if !ok {
		return nil, false
	}
	groups, ok := usageFilterValues(c, "group", 64)
	if !ok {
		return nil, false
	}
	req.query.Models, req.query.Groups = models, groups
	return req, true
}

// usageFilterValues reads a multi-value filter given as a comma-separated
// list, a repeated parameter, or both (model=a,b&model=c). Empty items are
// skipped and duplicates removed. It writes the error response and returns
// false when there are too many values or one is too long.
func usageFilterValues(c *gin.Context, name string, maxLen int) ([]string, bool) {
	var values []string
	for _, param := range c.QueryArray(name) {
		for value := range strings.SplitSeq(param, ",") {
			value = strings.TrimSpace(value)
			if value == "" || slices.Contains(values, value) {
				continue
			}
			if len(value) > maxLen || len(values) == usageMaxFilterValues {
				usageError(c, http.StatusBadRequest, "invalid_parameter", i18n.MsgUsageInvalidParam, map[string]any{"Name": name})
				return nil, false
			}
			values = append(values, value)
		}
	}
	return values, true
}

// usageDataRange reports the oldest retained log and whether the requested
// range is fully covered by retained, recorded logs.
func usageDataRange(ctx context.Context, start int64) (int64, bool, error) {
	availableFrom, err := model.LogDataAvailableFrom(ctx)
	if err != nil {
		return 0, false, err
	}
	complete := common.LogConsumeEnabled && (availableFrom == 0 || start >= availableFrom)
	return availableFrom, complete, nil
}

func usageMetrics(row model.UsageAggregateRow, rate float64) dto.UsageMetrics {
	net := row.GrossQuota - row.RefundedQuota
	return dto.UsageMetrics{
		NetCost:          service.QuotaCost(net, rate),
		GrossCost:        service.QuotaCost(row.GrossQuota, rate),
		RefundedCost:     service.QuotaCost(row.RefundedQuota, rate),
		NetQuota:         net,
		GrossQuota:       row.GrossQuota,
		RefundedQuota:    row.RefundedQuota,
		ChargeCount:      row.ChargeCount,
		RefundCount:      row.RefundCount,
		ErrorCount:       row.ErrorCount,
		PromptTokens:     row.PromptTokens,
		CompletionTokens: row.CompletionTokens,
	}
}

// GetUsageSummary returns the charges, refunds, and errors of the calling
// token (or its whole account) in [start_time, end_time).
func GetUsageSummary(c *gin.Context) {
	req, ok := parseUsageRequest(c)
	if !ok {
		return
	}

	groupBy := strings.ReplaceAll(c.DefaultQuery("group_by", "none"), " ", "")
	byModel, byDay := false, false
	switch groupBy {
	case "none":
	case "model":
		byModel = true
	case "day":
		byDay = true
	case "model,day", "day,model":
		groupBy = "model,day"
		byModel, byDay = true, true
	default:
		usageError(c, http.StatusBadRequest, "invalid_parameter", i18n.MsgUsageInvalidParam, map[string]any{"Name": "group_by"})
		return
	}
	offsetSeconds := usageDefaultUtcOffset
	utcOffset := ""
	if byDay {
		utcOffset = "+08:00"
		if value := usageQueryValue(c, "utc_offset"); value != "" {
			t, err := time.Parse("Z07:00", value)
			if err != nil {
				usageError(c, http.StatusBadRequest, "invalid_parameter", i18n.MsgUsageInvalidParam, map[string]any{"Name": "utc_offset"})
				return
			}
			_, offsetSeconds = t.Zone()
			if offsetSeconds < -12*3600 || offsetSeconds > 14*3600 {
				usageError(c, http.StatusBadRequest, "invalid_parameter", i18n.MsgUsageInvalidParam, map[string]any{"Name": "utc_offset"})
				return
			}
			utcOffset = t.Format("-07:00")
		}
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), usageQueryTimeout)
	defer cancel()
	availableFrom, complete, err := usageDataRange(ctx, req.query.Start)
	var rows []model.UsageAggregateRow
	if err == nil {
		rows, err = model.AggregateUsage(ctx, req.query, byModel, byDay, offsetSeconds)
	}
	if err != nil {
		common.SysError(common.LogText("failed to query usage summary: %s", err.Error()))
		usageError(c, http.StatusInternalServerError, "usage_query_failed", i18n.MsgUsageQueryFailed)
		return
	}

	currency, rate := service.UsageCurrency()
	resp := dto.UsageSummaryResponse{
		Object:            "usage.summary",
		Scope:             req.scope,
		StartTime:         req.query.Start,
		EndTime:           req.query.End,
		AsOf:              req.asOf,
		DataAvailableFrom: availableFrom,
		DataComplete:      complete,
		GroupBy:           groupBy,
		UtcOffset:         utcOffset,
		Currency:          currency,
		ExchangeRate:      rate,
		QuotaPerUnit:      common.QuotaPerUnit,
		Breakdown:         []dto.UsageBreakdownItem{},
	}
	if req.scope == "token" {
		resp.TokenName = req.token.Name
	}

	var total model.UsageAggregateRow
	for _, row := range rows {
		total.GrossQuota += row.GrossQuota
		total.RefundedQuota += row.RefundedQuota
		total.ChargeCount += row.ChargeCount
		total.RefundCount += row.RefundCount
		total.ErrorCount += row.ErrorCount
		total.PromptTokens += row.PromptTokens
		total.CompletionTokens += row.CompletionTokens
		if !byModel && !byDay {
			continue
		}
		item := dto.UsageBreakdownItem{UsageMetrics: usageMetrics(row, rate)}
		if byModel {
			item.Model = row.Model
		}
		if byDay {
			item.DayStart = row.DayBucket*86400 - int64(offsetSeconds)
			item.Date = time.Unix(row.DayBucket*86400, 0).UTC().Format(time.DateOnly)
		}
		resp.Breakdown = append(resp.Breakdown, item)
	}
	resp.Summary = usageMetrics(total, rate)
	slices.SortFunc(resp.Breakdown, func(a, b dto.UsageBreakdownItem) int {
		return cmp.Or(cmp.Compare(a.DayStart, b.DayStart), strings.Compare(a.Model, b.Model))
	})

	resp.Balance.TokenUnlimited = req.token.UnlimitedQuota
	if !req.token.UnlimitedQuota {
		remaining := req.token.RemainQuota
		cost := service.QuotaCost(int64(remaining), rate)
		resp.Balance.TokenRemainingQuota = &remaining
		resp.Balance.TokenRemainingCost = &cost
	}
	if req.scope == "account" || req.token.AllowUserQuotaQuery {
		if userQuota, err := model.GetUserQuota(req.token.UserId, false); err == nil {
			cost := service.QuotaCost(int64(userQuota), rate)
			resp.Balance.UserRemainingQuota = &userQuota
			resp.Balance.UserRemainingCost = &cost
		}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, resp)
}

var usageRecordTypes = map[string]int{
	"consume": model.LogTypeConsume,
	"refund":  model.LogTypeRefund,
	"error":   model.LogTypeError,
}

func encodeUsageCursor(cursor model.UsageCursor) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(cursor.CreatedAt, 10) + ":" + cursor.Tie))
}

func decodeUsageCursor(value string) (*model.UsageCursor, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, false
	}
	createdAt, tie, found := strings.Cut(string(raw), ":")
	if !found || tie == "" || len(tie) > 128 {
		return nil, false
	}
	seconds, err := strconv.ParseInt(createdAt, 10, 64)
	if err != nil || seconds <= 0 {
		return nil, false
	}
	return &model.UsageCursor{CreatedAt: seconds, Tie: tie}, true
}

// GetUsageRecords lists the billing logs of the calling token (or its whole
// account) in [start_time, end_time), newest first, with cursor pagination.
func GetUsageRecords(c *gin.Context) {
	req, ok := parseUsageRequest(c)
	if !ok {
		return
	}

	logTypes := []int{model.LogTypeConsume, model.LogTypeRefund}
	if value := strings.TrimSpace(c.Query("type")); value != "" && value != "all" {
		logTypes = logTypes[:0]
		for name := range strings.SplitSeq(value, ",") {
			logType, known := usageRecordTypes[strings.TrimSpace(name)]
			if !known {
				usageError(c, http.StatusBadRequest, "invalid_parameter", i18n.MsgUsageInvalidParam, map[string]any{"Name": "type"})
				return
			}
			if !slices.Contains(logTypes, logType) {
				logTypes = append(logTypes, logType)
			}
		}
	} else if value == "all" {
		logTypes = append(logTypes, model.LogTypeError)
	}
	limit := usageRecordsDefaultSize
	if value := c.Query("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > usageRecordsMaxSize {
			usageError(c, http.StatusBadRequest, "invalid_parameter", i18n.MsgUsageInvalidParam, map[string]any{"Name": "limit"})
			return
		}
		limit = parsed
	}
	var cursor *model.UsageCursor
	if value := c.Query("cursor"); value != "" {
		if cursor, ok = decodeUsageCursor(value); !ok {
			usageError(c, http.StatusBadRequest, "invalid_parameter", i18n.MsgUsageInvalidParam, map[string]any{"Name": "cursor"})
			return
		}
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), usageQueryTimeout)
	defer cancel()
	availableFrom, complete, err := usageDataRange(ctx, req.query.Start)
	var rows []model.UsageRecordRow
	if err == nil {
		rows, err = model.ListUsageRecords(ctx, req.query, logTypes, cursor, limit+1)
	}
	if err != nil {
		common.SysError(common.LogText("failed to query usage records: %s", err.Error()))
		usageError(c, http.StatusInternalServerError, "usage_query_failed", i18n.MsgUsageQueryFailed)
		return
	}

	currency, rate := service.UsageCurrency()
	resp := dto.UsageRecordsResponse{
		Object:            "list",
		Scope:             req.scope,
		StartTime:         req.query.Start,
		EndTime:           req.query.End,
		AsOf:              req.asOf,
		DataAvailableFrom: availableFrom,
		DataComplete:      complete,
		Currency:          currency,
		ExchangeRate:      rate,
		QuotaPerUnit:      common.QuotaPerUnit,
		Data:              make([]dto.UsageRecord, 0, min(len(rows), limit)),
		HasMore:           len(rows) > limit,
	}
	for _, row := range rows[:min(len(rows), limit)] {
		record := dto.UsageRecord{
			CreatedAt:        row.CreatedAt,
			Model:            row.ModelName,
			Group:            row.Group,
			Quota:            row.Quota,
			Cost:             service.QuotaCost(int64(row.Quota), rate),
			PromptTokens:     row.PromptTokens,
			CompletionTokens: row.CompletionTokens,
			UseTime:          row.UseTime,
			IsStream:         row.IsStream,
			RequestId:        row.RequestId,
		}
		for name, logType := range usageRecordTypes {
			if logType == row.Type {
				record.Type = name
			}
		}
		if req.scope == "account" {
			record.TokenName = row.TokenName
		}
		// Only the task id is read from other; the rest may hold internal details.
		var other struct {
			TaskId any `json:"task_id"`
		}
		if row.Other != "" && common.UnmarshalJsonStr(row.Other, &other) == nil {
			if taskId, isString := other.TaskId.(string); isString {
				record.TaskId = taskId
			}
		}
		resp.Data = append(resp.Data, record)
	}
	if resp.HasMore {
		last := rows[limit-1]
		resp.NextCursor = encodeUsageCursor(model.UsageCursor{CreatedAt: last.CreatedAt, Tie: model.UsageRecordTie(last)})
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, resp)
}
