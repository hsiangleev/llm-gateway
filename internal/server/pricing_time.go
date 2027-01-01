package server

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"llm-gateway/internal/store"
)

type timeRulePayload struct {
	Name        string  `json:"name"`
	Model       string  `json:"model"`
	Weekdays    int     `json:"weekdays"`
	StartMinute int     `json:"start_minute"`
	EndMinute   int     `json:"end_minute"`
	Multiplier  float64 `json:"multiplier"`
	Enabled     *bool   `json:"enabled"`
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
	if payload.Weekdays < 1 || payload.Weekdays > 127 {
		return rule, errors.New("生效日期无效")
	}
	if payload.StartMinute < 0 || payload.StartMinute > 1439 || payload.EndMinute < 0 || payload.EndMinute > 1439 {
		return rule, errors.New("时间必须在 00:00 到 23:59 之间")
	}
	if payload.StartMinute == payload.EndMinute {
		return rule, errors.New("开始时间和结束时间不能相同")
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
	rule.Weekdays = payload.Weekdays
	rule.StartMinute = payload.StartMinute
	rule.EndMinute = payload.EndMinute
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
			return fmt.Errorf("与规则「%s」的时间段重叠", label)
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
