package store

import (
	"context"
	"database/sql"
	"fmt"
	"math/bits"
	"sort"
	"strconv"
	"strings"
	"time"
)

type PricingTimeRule struct {
	ID              int64   `json:"id"`
	Name            string  `json:"name"`
	Model           string  `json:"model"`
	Weekdays        int     `json:"weekdays"`
	StartMinute     int     `json:"start_minute"`
	EndMinute       int     `json:"end_minute"`
	AllDay          bool    `json:"all_day"`
	StartDate       string  `json:"start_date"`
	EndDate         string  `json:"end_date"`
	Holiday         bool    `json:"holiday"`
	ExcludeAdjusted bool    `json:"exclude_adjusted"`
	Multiplier      float64 `json:"multiplier"`
	Enabled         bool    `json:"enabled"`
	CreatedAt       int64   `json:"created_at"`
	UpdatedAt       int64   `json:"updated_at"`
}

const pricingTimeRuleCols = `id, name, model, weekdays, start_minute, end_minute, all_day, start_date, end_date, holiday, exclude_adjusted, multiplier, enabled, created_at, updated_at`

func scanPricingTimeRule(row Scanner) (*PricingTimeRule, error) {
	var r PricingTimeRule
	var allDay, holiday, excludeAdjusted, enabled int
	if err := row.Scan(&r.ID, &r.Name, &r.Model, &r.Weekdays, &r.StartMinute, &r.EndMinute,
		&allDay, &r.StartDate, &r.EndDate, &holiday, &excludeAdjusted, &r.Multiplier, &enabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	r.AllDay = allDay != 0
	r.Holiday = holiday != 0
	r.ExcludeAdjusted = excludeAdjusted != 0
	r.Enabled = enabled != 0
	return &r, nil
}

func (s *Store) ListPricingTimeRules(ctx context.Context) ([]PricingTimeRule, error) {
	return s.listPricingTimeRules(ctx, false)
}

func (s *Store) ListEnabledPricingTimeRules(ctx context.Context) ([]PricingTimeRule, error) {
	return s.listPricingTimeRules(ctx, true)
}

func (s *Store) listPricingTimeRules(ctx context.Context, enabledOnly bool) ([]PricingTimeRule, error) {
	where := ""
	if enabledOnly {
		where = ` WHERE enabled = 1`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+pricingTimeRuleCols+` FROM pricing_time_rules`+where+` ORDER BY model ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PricingTimeRule{}
	for rows.Next() {
		rule, err := scanPricingTimeRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rule)
	}
	return out, rows.Err()
}

func (s *Store) GetPricingTimeRule(ctx context.Context, id int64) (*PricingTimeRule, error) {
	return scanPricingTimeRule(s.db.QueryRowContext(ctx, `SELECT `+pricingTimeRuleCols+` FROM pricing_time_rules WHERE id = ?`, id))
}

func (s *Store) CreatePricingTimeRule(ctx context.Context, rule PricingTimeRule) (*PricingTimeRule, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `INSERT INTO pricing_time_rules(name, model, weekdays, start_minute, end_minute, all_day, start_date, end_date, holiday, exclude_adjusted, multiplier, enabled, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		truncate(rule.Name, 120), truncate(rule.Model, 256), rule.Weekdays, rule.StartMinute, rule.EndMinute,
		boolInt(rule.AllDay), rule.StartDate, rule.EndDate, boolInt(rule.Holiday), boolInt(rule.ExcludeAdjusted), rule.Multiplier, boolInt(rule.Enabled), now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	rule.ID = id
	rule.CreatedAt = now
	rule.UpdatedAt = now
	return &rule, nil
}

func (s *Store) UpdatePricingTimeRule(ctx context.Context, rule PricingTimeRule) error {
	res, err := s.db.ExecContext(ctx, `UPDATE pricing_time_rules SET name = ?, model = ?, weekdays = ?, start_minute = ?,
		end_minute = ?, all_day = ?, start_date = ?, end_date = ?, holiday = ?, exclude_adjusted = ?, multiplier = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		truncate(rule.Name, 120), truncate(rule.Model, 256), rule.Weekdays, rule.StartMinute, rule.EndMinute,
		boolInt(rule.AllDay), rule.StartDate, rule.EndDate, boolInt(rule.Holiday), boolInt(rule.ExcludeAdjusted), rule.Multiplier, boolInt(rule.Enabled), time.Now().UnixMilli(), rule.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeletePricingTimeRule(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM pricing_time_rules WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func localMinuteOfWeek(ms int64, loc *time.Location) int {
	t := time.UnixMilli(ms).In(loc)
	return int(t.Weekday())*1440 + t.Hour()*60 + t.Minute()
}

func localDay(ms int64, loc *time.Location) string {
	return time.UnixMilli(ms).In(loc).Format("2006-01-02")
}

func (s *Store) backfillLocalMinutes(ctx context.Context) error {
	type pendingRow struct {
		id int64
		ms int64
	}
	load := func(query string) ([]pendingRow, error) {
		rows, err := s.db.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []pendingRow
		for rows.Next() {
			var row pendingRow
			if err := rows.Scan(&row.id, &row.ms); err != nil {
				return nil, err
			}
			out = append(out, row)
		}
		return out, rows.Err()
	}
	requests, err := load(`SELECT id, created_at FROM requests WHERE local_minute_of_week < 0 OR local_day = ''`)
	if err != nil {
		return err
	}
	imports, err := load(`SELECT id, bucket_ms FROM usage_import_hourly WHERE local_minute_of_week < 0 OR local_day = ''`)
	if err != nil {
		return err
	}
	if len(requests) == 0 && len(imports) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if len(requests) > 0 {
		stmt, err := tx.PrepareContext(ctx, `UPDATE requests SET local_minute_of_week = ?, local_day = ? WHERE id = ?`)
		if err != nil {
			return err
		}
		for _, row := range requests {
			if _, err := stmt.ExecContext(ctx, localMinuteOfWeek(row.ms, s.loc), localDay(row.ms, s.loc), row.id); err != nil {
				stmt.Close()
				return err
			}
		}
		stmt.Close()
	}
	if len(imports) > 0 {
		stmt, err := tx.PrepareContext(ctx, `UPDATE usage_import_hourly SET local_minute_of_week = ?, local_day = ? WHERE id = ?`)
		if err != nil {
			return err
		}
		for _, row := range imports {
			mid := row.ms + 30*60*1000
			if _, err := stmt.ExecContext(ctx, localMinuteOfWeek(mid, s.loc), localDay(mid, s.loc), row.id); err != nil {
				stmt.Close()
				return err
			}
		}
		stmt.Close()
	}
	return tx.Commit()
}

func pricingWeekdayCondition(alias string, weekdays int, previousDay, excludeHolidays, excludeAdjusted bool) string {
	if weekdays == 127 {
		return "1 = 1"
	}
	weekdayExpr := fmt.Sprintf("(%s.local_minute_of_week / 1440)", alias)
	dayExpr := fmt.Sprintf("%s.local_day", alias)
	if previousDay {
		weekdayExpr = fmt.Sprintf("((%s.local_minute_of_week / 1440 + 6) %% 7)", alias)
		dayExpr = fmt.Sprintf("date(%s.local_day, '-1 day')", alias)
	}
	adjusted := fmt.Sprintf("(%s IN (SELECT day FROM pricing_holidays WHERE off_day = 0))", dayExpr)
	if excludeAdjusted {
		adjusted = "(1 = 0)"
	}
	holiday := fmt.Sprintf("(%s IN (SELECT day FROM pricing_holidays WHERE off_day = 1))", dayExpr)
	exclude := "1 = 1"
	if excludeHolidays {
		exclude = fmt.Sprintf("(NOT %s)", holiday)
	}
	if weekdays == 62 {
		return fmt.Sprintf("(%s AND (%s OR %s IN (1,2,3,4,5)))", exclude, adjusted, weekdayExpr)
	}
	if weekdays == 65 {
		return fmt.Sprintf("(%s AND NOT %s AND %s IN (0,6))", exclude, adjusted, weekdayExpr)
	}
	var days []string
	for day := 0; day < 7; day++ {
		if weekdays&(1<<day) != 0 {
			days = append(days, strconv.Itoa(day))
		}
	}
	if len(days) == 0 {
		return "1 = 0"
	}
	if weekdays&62 != 0 {
		return fmt.Sprintf("(%s AND ((NOT %s AND %s IN (%s)) OR %s))", exclude, adjusted, weekdayExpr, strings.Join(days, ","), adjusted)
	}
	return fmt.Sprintf("(%s AND NOT %s AND %s IN (%s))", exclude, adjusted, weekdayExpr, strings.Join(days, ","))
}

func costRowExpression(alias, modelExpr string, rules []PricingTimeRule) string {
	base := fmt.Sprintf(`(MAX(COALESCE(%[1]s.prompt_tokens, 0) - COALESCE(%[1]s.cached_tokens, 0), 0) * COALESCE(p.input_per_million, 0)
		+ COALESCE(%[1]s.cached_tokens, 0) * COALESCE(p.cache_read_per_million, 0)
		+ COALESCE(%[1]s.cache_write_tokens, 0) * COALESCE(p.cache_write_per_million, 0)
		+ COALESCE(%[1]s.completion_tokens, 0) * COALESCE(p.output_per_million, 0)) / 1000000.0`, alias)
	if len(rules) == 0 {
		return base
	}
	dated := make([]PricingTimeRule, 0, len(rules))
	holidays := make([]PricingTimeRule, 0, len(rules))
	weekly := make([]PricingTimeRule, 0, len(rules))
	for _, rule := range rules {
		switch {
		case rule.StartDate != "" && rule.EndDate != "":
			dated = append(dated, rule)
		case rule.Holiday:
			holidays = append(holidays, rule)
		default:
			weekly = append(weekly, rule)
		}
	}
	sort.SliceStable(weekly, func(i, j int) bool {
		return bits.OnesCount8(uint8(weekly[i].Weekdays)) < bits.OnesCount8(uint8(weekly[j].Weekdays))
	})
	ordered := make([]PricingTimeRule, 0, len(rules))
	ordered = append(ordered, dated...)
	ordered = append(ordered, holidays...)
	ordered = append(ordered, weekly...)
	var b strings.Builder
	b.WriteString("(")
	b.WriteString(base)
	b.WriteString(") * CASE")
	for _, rule := range ordered {
		model := strings.ReplaceAll(rule.Model, "'", "''")
		var parts []string
		if rule.StartDate != "" && rule.EndDate != "" {
			parts = append(parts, fmt.Sprintf("%s.local_day >= '%s' AND %s.local_day <= '%s'",
				alias, strings.ReplaceAll(rule.StartDate, "'", "''"), alias, strings.ReplaceAll(rule.EndDate, "'", "''")))
		}
		if rule.Holiday {
			parts = append(parts, fmt.Sprintf("%s.local_day IN (SELECT day FROM pricing_holidays WHERE off_day = 1)", alias))
		}
		minuteExpr := fmt.Sprintf("(%s.local_minute_of_week %% 1440)", alias)
		excludeHolidays := rule.StartDate == "" && rule.EndDate == "" && !rule.Holiday
		if rule.AllDay {
			if !rule.Holiday {
				parts = append(parts, pricingWeekdayCondition(alias, rule.Weekdays, false, excludeHolidays, rule.ExcludeAdjusted))
			}
		} else if rule.StartMinute < rule.EndMinute {
			condition := fmt.Sprintf("%s >= %d AND %s < %d", minuteExpr, rule.StartMinute, minuteExpr, rule.EndMinute)
			if !rule.Holiday {
				condition = fmt.Sprintf("(%s) AND (%s)", pricingWeekdayCondition(alias, rule.Weekdays, false, excludeHolidays, rule.ExcludeAdjusted), condition)
			}
			parts = append(parts, condition)
		} else {
			late := fmt.Sprintf("%s >= %d", minuteExpr, rule.StartMinute)
			early := fmt.Sprintf("%s < %d", minuteExpr, rule.EndMinute)
			if !rule.Holiday {
				late = fmt.Sprintf("(%s) AND %s", pricingWeekdayCondition(alias, rule.Weekdays, false, excludeHolidays, rule.ExcludeAdjusted), late)
				early = fmt.Sprintf("(%s) AND %s", pricingWeekdayCondition(alias, rule.Weekdays, true, excludeHolidays, rule.ExcludeAdjusted), early)
			}
			parts = append(parts, fmt.Sprintf("((%s) OR (%s))", late, early))
		}
		condition := "1 = 1"
		if len(parts) > 0 {
			condition = strings.Join(parts, " AND ")
		}
		b.WriteString(" WHEN ")
		b.WriteString(modelExpr)
		b.WriteString(" = '")
		b.WriteString(model)
		b.WriteString("' AND (")
		b.WriteString(condition)
		b.WriteString(") THEN ")
		b.WriteString(strconv.FormatFloat(rule.Multiplier, 'f', -1, 64))
	}
	b.WriteString(" ELSE 1.0 END")
	return b.String()
}

func costExpression(alias, modelExpr string, rules []PricingTimeRule) string {
	return fmt.Sprintf(`COALESCE(SUM(%s), 0)`, costRowExpression(alias, modelExpr, rules))
}
