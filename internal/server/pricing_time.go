package server

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"llm-gateway/internal/store"
)

type timeRulePayload struct {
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
	Enabled         *bool   `json:"enabled"`
}

func normalizeTimeRule(payload timeRulePayload, existing *store.PricingTimeRule) (store.PricingTimeRule, error) {
	var rule store.PricingTimeRule
	if existing != nil {
		rule = *existing
	}
	name := strings.TrimSpace(payload.Name)
	if name != "" {
		if len([]rune(name)) > 80 {
			return rule, errors.New("名称不能超过 80 个字符")
		}
		if strings.ContainsAny(name, "\r\n\t") {
			return rule, errors.New("名称不能包含控制字符")
		}
	}
	model, err := validateModelName(payload.Model, "模型")
	if err != nil {
		return rule, err
	}
	startDate := strings.TrimSpace(payload.StartDate)
	endDate := strings.TrimSpace(payload.EndDate)
	if payload.Holiday {
		if startDate != "" || endDate != "" {
			return rule, errors.New("法定节假日规则不需要填写日期范围")
		}
	} else {
		if payload.Weekdays < 1 || payload.Weekdays > 127 {
			return rule, errors.New("生效日期无效")
		}
		if (startDate == "") != (endDate == "") {
			return rule, errors.New("开始日期和结束日期需同时填写")
		}
		if startDate != "" {
			if _, err := time.Parse("2006-01-02", startDate); err != nil {
				return rule, errors.New("开始日期格式无效")
			}
			if _, err := time.Parse("2006-01-02", endDate); err != nil {
				return rule, errors.New("结束日期格式无效")
			}
			if startDate > endDate {
				return rule, errors.New("开始日期不能晚于结束日期")
			}
		}
	}
	weekdays := payload.Weekdays
	if payload.Holiday {
		weekdays = 127
	}
	startMinute, endMinute := payload.StartMinute, payload.EndMinute
	if payload.AllDay {
		startMinute, endMinute = 0, 0
	} else {
		if startMinute < 0 || startMinute > 1439 || endMinute < 0 || endMinute > 1439 {
			return rule, errors.New("时间必须在 00:00 到 23:59 之间")
		}
		if startMinute == endMinute {
			return rule, errors.New("开始时间和结束时间不能相同")
		}
	}
	if math.IsNaN(payload.Multiplier) || math.IsInf(payload.Multiplier, 0) || payload.Multiplier <= 0 || payload.Multiplier > 100 {
		return rule, errors.New("倍率必须大于 0 且不超过 100")
	}
	enabled := true
	if payload.Enabled != nil {
		enabled = *payload.Enabled
	}
	rule.Name = name
	rule.Model = model
	rule.Weekdays = weekdays
	rule.StartMinute = startMinute
	rule.EndMinute = endMinute
	rule.AllDay = payload.AllDay
	rule.StartDate = startDate
	rule.EndDate = endDate
	rule.Holiday = payload.Holiday
	rule.ExcludeAdjusted = payload.ExcludeAdjusted
	rule.Multiplier = payload.Multiplier
	rule.Enabled = enabled
	return rule, nil
}

func timeRuleIntervals(rule store.PricingTimeRule) [][2]int {
	var intervals [][2]int
	for day := 0; day < 7; day++ {
		if rule.Weekdays&(1<<day) == 0 {
			continue
		}
		base := day * 1440
		if rule.AllDay {
			intervals = append(intervals, [2]int{base, base + 1440})
			continue
		}
		if rule.StartMinute < rule.EndMinute {
			intervals = append(intervals, [2]int{base + rule.StartMinute, base + rule.EndMinute})
			continue
		}
		intervals = append(intervals, [2]int{base + rule.StartMinute, base + 1440})
		if rule.EndMinute > 0 {
			nextBase := ((day + 1) % 7) * 1440
			intervals = append(intervals, [2]int{nextBase, nextBase + rule.EndMinute})
		}
	}
	return intervals
}

func timeRulesOverlap(a, b store.PricingTimeRule) bool {
	if !a.Enabled || !b.Enabled || a.Model != b.Model {
		return false
	}
	aDated := a.StartDate != "" && a.EndDate != ""
	bDated := b.StartDate != "" && b.EndDate != ""
	// A date-specific rule overrides a holiday or recurring weekly rule on those dates.
	if aDated != bDated {
		return false
	}
	if aDated && bDated {
		if a.StartDate > b.EndDate || b.StartDate > a.EndDate {
			return false
		}
	}
	aHoliday := a.Holiday && !aDated
	bHoliday := b.Holiday && !bDated
	// A statutory holiday rule overrides a recurring weekly rule on holidays.
	if aHoliday != bHoliday {
		return false
	}
	if !aDated && !bDated && !aHoliday && !bHoliday && a.Weekdays != b.Weekdays {
		// Different weekday scopes are allowed; the narrower weekday scope
		// (for example weekend vs every day) takes precedence in cost SQL.
		return false
	}
	ai := timeRuleIntervals(a)
	bi := timeRuleIntervals(b)
	for _, x := range ai {
		for _, y := range bi {
			if x[0] < y[1] && y[0] < x[1] {
				return true
			}
		}
	}
	return false
}

func (s *Server) validateTimeRuleOverlap(r *http.Request, rule store.PricingTimeRule, selfID int64) error {
	if !rule.Enabled {
		return nil
	}
	rules, err := s.store.ListPricingTimeRules(r.Context())
	if err != nil {
		return err
	}
	for _, existing := range rules {
		if existing.ID == selfID {
			continue
		}
		if timeRulesOverlap(rule, existing) {
			label := existing.Name
			if label == "" {
				label = existing.Model
			}
			return fmt.Errorf("与规则「%s」的时间段重叠（相同日期范围和星期的规则不能重叠；周末等更具体的星期规则可覆盖每天规则，法定节假日规则可覆盖星期规则，指定日期规则可覆盖所有循环规则）", label)
		}
	}
	return nil
}

func (s *Server) handlePricingTimeRulesList(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	rules, err := s.store.ListPricingTimeRules(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": rules, "timezone": s.cfg.Timezone.String(),
	})
}

func (s *Server) handlePricingTimeRuleCreate(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	var payload timeRulePayload
	if !readAdminJSON(w, r, &payload) {
		return
	}
	rule, err := normalizeTimeRule(payload, nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_time_rule", err.Error())
		return
	}
	if err := s.validateTimeRuleOverlap(r, rule, 0); err != nil {
		writeError(w, http.StatusBadRequest, "time_rule_overlap", err.Error())
		return
	}
	created, err := s.store.CreatePricingTimeRule(r.Context(), rule)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"rule": created})
}

func (s *Server) handlePricingTimeRuleUpdate(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	existing, err := s.store.GetPricingTimeRule(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "分时规则不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	var payload timeRulePayload
	if !readAdminJSON(w, r, &payload) {
		return
	}
	rule, err := normalizeTimeRule(payload, existing)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_time_rule", err.Error())
		return
	}
	if err := s.validateTimeRuleOverlap(r, rule, id); err != nil {
		writeError(w, http.StatusBadRequest, "time_rule_overlap", err.Error())
		return
	}
	if err := s.store.UpdatePricingTimeRule(r.Context(), rule); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "分时规则不存在")
		} else {
			writeServerError(w, err)
		}
		return
	}
	updated, err := s.store.GetPricingTimeRule(r.Context(), id)
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": updated})
}

func (s *Server) handlePricingTimeRuleDelete(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的 ID")
		return
	}
	deleted, err := s.store.DeletePricingTimeRule(r.Context(), id)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "not_found", "分时规则不存在")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
