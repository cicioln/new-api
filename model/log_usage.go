package model

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

// UsageQuery selects the billing logs read by the /v1/usage API. TokenId
// limits the query to one token; otherwise UserId selects the whole account.
// The time range is half-open: Start <= created_at < End.
type UsageQuery struct {
	UserId  int
	TokenId int
	Start   int64
	End     int64
	Models  []string
	Groups  []string
}

// UsageAggregateRow is one bucket of AggregateUsage. Model is set when
// grouping by model and DayBucket when grouping by day.
type UsageAggregateRow struct {
	Model            string `gorm:"column:model"`
	DayBucket        int64  `gorm:"column:day_bucket"`
	GrossQuota       int64  `gorm:"column:gross_quota"`
	RefundedQuota    int64  `gorm:"column:refunded_quota"`
	ChargeCount      int64  `gorm:"column:charge_count"`
	RefundCount      int64  `gorm:"column:refund_count"`
	ErrorCount       int64  `gorm:"column:error_count"`
	PromptTokens     int64  `gorm:"column:prompt_tokens"`
	CompletionTokens int64  `gorm:"column:completion_tokens"`
}

// UsageRecordRow is one billing log returned by ListUsageRecords.
type UsageRecordRow struct {
	Id               int64  `gorm:"column:id"`
	CreatedAt        int64  `gorm:"column:created_at"`
	Type             int    `gorm:"column:type"`
	ModelName        string `gorm:"column:model_name"`
	Group            string `gorm:"column:log_group"`
	TokenName        string `gorm:"column:token_name"`
	Quota            int    `gorm:"column:quota"`
	PromptTokens     int    `gorm:"column:prompt_tokens"`
	CompletionTokens int    `gorm:"column:completion_tokens"`
	UseTime          int    `gorm:"column:use_time"`
	IsStream         bool   `gorm:"column:is_stream"`
	RequestId        string `gorm:"column:request_id"`
	Other            string `gorm:"column:other"`
}

// UsageCursor is the position after the last record of a page. ClickHouse
// logs have no unique id, so they break created_at ties by request_id.
type UsageCursor struct {
	CreatedAt int64
	Tie       string
}

// usageLogTypes are the log types the usage API reads.
var usageLogTypes = []int{LogTypeConsume, LogTypeError, LogTypeRefund}

func (q UsageQuery) apply(tx *gorm.DB) *gorm.DB {
	if q.TokenId > 0 {
		tx = tx.Where("token_id = ?", q.TokenId)
	} else {
		tx = tx.Where("user_id = ?", q.UserId)
	}
	tx = tx.Where("created_at >= ? AND created_at < ?", q.Start, q.End)
	if len(q.Models) > 0 {
		tx = tx.Where("model_name IN ?", q.Models)
	}
	if len(q.Groups) > 0 {
		tx = tx.Where(logGroupCol+" IN ?", q.Groups)
	}
	return tx
}

// usageDayBucketExpr numbers local days for a UTC offset in seconds. The
// offset is validated by the caller and formatted as an integer.
func usageDayBucketExpr(offsetSeconds int) string {
	switch common.LogDatabaseType() {
	case common.DatabaseTypeMySQL:
		return fmt.Sprintf("((created_at + %d) DIV 86400)", offsetSeconds)
	case common.DatabaseTypeClickHouse:
		return fmt.Sprintf("intDiv(created_at + %d, 86400)", offsetSeconds)
	default:
		// PostgreSQL bigint and SQLite integer division truncate; timestamps
		// are positive, so truncation is floor.
		return fmt.Sprintf("((created_at + %d) / 86400)", offsetSeconds)
	}
}

// AggregateUsage sums consume, refund, and error logs. byDay buckets by local
// day at dayOffsetSeconds from UTC.
func AggregateUsage(ctx context.Context, q UsageQuery, byModel bool, byDay bool, dayOffsetSeconds int) ([]UsageAggregateRow, error) {
	consume := strconv.Itoa(LogTypeConsume)
	refund := strconv.Itoa(LogTypeRefund)
	fields := []string{
		"COALESCE(SUM(CASE WHEN type = " + consume + " THEN quota ELSE 0 END), 0) AS gross_quota",
		"COALESCE(SUM(CASE WHEN type = " + refund + " THEN quota ELSE 0 END), 0) AS refunded_quota",
		"COALESCE(SUM(CASE WHEN type = " + consume + " THEN 1 ELSE 0 END), 0) AS charge_count",
		"COALESCE(SUM(CASE WHEN type = " + refund + " THEN 1 ELSE 0 END), 0) AS refund_count",
		"COALESCE(SUM(CASE WHEN type = " + strconv.Itoa(LogTypeError) + " THEN 1 ELSE 0 END), 0) AS error_count",
		"COALESCE(SUM(CASE WHEN type = " + consume + " THEN prompt_tokens ELSE 0 END), 0) AS prompt_tokens",
		"COALESCE(SUM(CASE WHEN type = " + consume + " THEN completion_tokens ELSE 0 END), 0) AS completion_tokens",
	}
	var groups []string
	if byModel {
		fields = append(fields, "model_name AS model")
		groups = append(groups, "model_name")
	}
	if byDay {
		bucket := usageDayBucketExpr(dayOffsetSeconds)
		fields = append(fields, bucket+" AS day_bucket")
		groups = append(groups, bucket)
	}
	tx := q.apply(LOG_DB.WithContext(ctx).Table("logs")).
		Where("type IN ?", usageLogTypes).
		Select(strings.Join(fields, ", "))
	if len(groups) > 0 {
		tx = tx.Group(strings.Join(groups, ", "))
	}
	var rows []UsageAggregateRow
	if err := tx.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func usageTieColumn() string {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return "request_id"
	}
	return "id"
}

// ListUsageRecords returns up to limit logs of the given types, newest first,
// strictly after cursor.
func ListUsageRecords(ctx context.Context, q UsageQuery, logTypes []int, cursor *UsageCursor, limit int) ([]UsageRecordRow, error) {
	tie := usageTieColumn()
	tx := q.apply(LOG_DB.WithContext(ctx).Table("logs")).
		Where("type IN ?", logTypes).
		Select("id, created_at, type, model_name, " + logGroupCol + " AS log_group, token_name, quota, " +
			"prompt_tokens, completion_tokens, use_time, is_stream, request_id, other")
	if cursor != nil {
		var tieValue any = cursor.Tie
		if tie == "id" {
			id, err := strconv.ParseInt(cursor.Tie, 10, 64)
			if err != nil {
				return nil, err
			}
			tieValue = id
		}
		tx = tx.Where("(created_at < ? OR (created_at = ? AND "+tie+" < ?))", cursor.CreatedAt, cursor.CreatedAt, tieValue)
	}
	var rows []UsageRecordRow
	err := tx.Order("created_at DESC, " + tie + " DESC").Limit(limit).Scan(&rows).Error
	return rows, err
}

// UsageRecordTie is the cursor tie value of a record.
func UsageRecordTie(row UsageRecordRow) string {
	if usageTieColumn() == "request_id" {
		return row.RequestId
	}
	return strconv.FormatInt(row.Id, 10)
}

var logDataAvailableFrom struct {
	sync.Mutex
	value     int64
	checkedAt time.Time
}

// LogDataAvailableFrom is the created_at of the oldest retained log, cached
// for five minutes. It is 0 when there are no logs.
func LogDataAvailableFrom(ctx context.Context) (int64, error) {
	logDataAvailableFrom.Lock()
	defer logDataAvailableFrom.Unlock()
	if !logDataAvailableFrom.checkedAt.IsZero() && time.Since(logDataAvailableFrom.checkedAt) < 5*time.Minute {
		return logDataAvailableFrom.value, nil
	}
	var row struct {
		Oldest *int64 `gorm:"column:oldest"`
	}
	if err := LOG_DB.WithContext(ctx).Table("logs").Select("MIN(created_at) AS oldest").Scan(&row).Error; err != nil {
		return 0, err
	}
	logDataAvailableFrom.value = 0
	if row.Oldest != nil {
		logDataAvailableFrom.value = *row.Oldest
	}
	logDataAvailableFrom.checkedAt = time.Now()
	return logDataAvailableFrom.value, nil
}

const logTokenTimeIndex = "idx_logs_token_time"

// startLogUsageIndexBuild creates the (token_id, created_at) index used by the
// token-scoped usage API in the background, so a large existing logs table
// does not delay startup. PostgreSQL builds it concurrently and MySQL InnoDB
// builds it online; ClickHouse is ordered by created_at and is skipped.
func startLogUsageIndexBuild() {
	if LOG_DB == nil || common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return
	}
	gopool.Go(func() {
		if err := ensureLogTokenTimeIndex(); err != nil {
			common.SysError(common.LogText("failed to create log index %s: %s", logTokenTimeIndex, err.Error()))
		}
	})
}

func ensureLogTokenTimeIndex() error {
	switch common.LogDatabaseType() {
	case common.DatabaseTypePostgreSQL:
		var valid []bool
		if err := LOG_DB.Raw(`SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
			WHERE c.relname = ? AND pg_table_is_visible(c.oid)`, logTokenTimeIndex).Scan(&valid).Error; err != nil {
			return err
		}
		if len(valid) > 0 && valid[0] {
			return nil
		}
		if len(valid) > 0 {
			// A failed concurrent build leaves an invalid index behind.
			if err := LOG_DB.Exec("DROP INDEX CONCURRENTLY IF EXISTS " + logTokenTimeIndex).Error; err != nil {
				return err
			}
		}
		var version int
		if err := LOG_DB.Raw("SELECT current_setting('server_version_num')::int").Scan(&version).Error; err != nil {
			return err
		}
		ddl := "CREATE INDEX CONCURRENTLY IF NOT EXISTS " + logTokenTimeIndex + " ON logs (token_id, created_at)"
		if version >= 110000 {
			ddl += ` INCLUDE (type, quota, model_name, "group", prompt_tokens, completion_tokens)`
		}
		common.SysLog(common.LogText("creating log index %s", logTokenTimeIndex))
		return LOG_DB.Exec(ddl).Error
	case common.DatabaseTypeMySQL:
		var count int64
		if err := LOG_DB.Raw(`SELECT COUNT(*) FROM information_schema.statistics
			WHERE table_schema = DATABASE() AND table_name = 'logs' AND index_name = ?`, logTokenTimeIndex).Scan(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return nil
		}
		common.SysLog(common.LogText("creating log index %s", logTokenTimeIndex))
		return LOG_DB.Exec("CREATE INDEX " + logTokenTimeIndex + " ON logs (token_id, created_at)").Error
	default:
		return LOG_DB.Exec("CREATE INDEX IF NOT EXISTS " + logTokenTimeIndex + " ON logs (token_id, created_at)").Error
	}
}
