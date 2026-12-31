package server

import (
	"bytes"
	"encoding/json"
)

type usagePayload struct {
	PromptTokens             *int64 `json:"prompt_tokens"`
	CompletionTokens         *int64 `json:"completion_tokens"`
	TotalTokens              *int64 `json:"total_tokens"`
	InputTokens              *int64 `json:"input_tokens"`
	OutputTokens             *int64 `json:"output_tokens"`
	PromptCacheHitTokens     *int64 `json:"prompt_cache_hit_tokens"`
	CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
	PromptCacheWriteTokens   *int64 `json:"prompt_cache_write_tokens"`
	CacheWriteTokens         *int64 `json:"cache_write_tokens"`
	CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
	PromptTokensDetails      *struct {
		CachedTokens     *int64 `json:"cached_tokens"`
		CacheWriteTokens *int64 `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
	InputTokensDetails *struct {
		CachedTokens     *int64 `json:"cached_tokens"`
		CacheWriteTokens *int64 `json:"cache_write_tokens"`
	} `json:"input_tokens_details"`
}

type usageInfo struct {
	PromptTokens     *int64
	CompletionTokens *int64
	TotalTokens      *int64
	CachedTokens     *int64
	CacheWriteTokens *int64
}

func convertUsage(u *usagePayload) *usageInfo {
	if u == nil {
		return nil
	}
	prompt := firstInt64(u.PromptTokens, u.InputTokens)
	completion := firstInt64(u.CompletionTokens, u.OutputTokens)
	total := u.TotalTokens
	if total == nil && (prompt != nil || completion != nil) {
		v := int64(0)
		if prompt != nil {
			v += *prompt
		}
		if completion != nil {
			v += *completion
		}
		total = &v
	}
	var cached *int64
	if u.PromptTokensDetails != nil {
		cached = u.PromptTokensDetails.CachedTokens
	}
	if cached == nil && u.InputTokensDetails != nil {
		cached = u.InputTokensDetails.CachedTokens
	}
	if cached == nil {
		cached = firstInt64(u.PromptCacheHitTokens, u.CacheReadInputTokens)
	}
	var cacheWrite *int64
	if u.PromptTokensDetails != nil {
		cacheWrite = u.PromptTokensDetails.CacheWriteTokens
	}
	if cacheWrite == nil && u.InputTokensDetails != nil {
		cacheWrite = u.InputTokensDetails.CacheWriteTokens
	}
	if cacheWrite == nil {
		cacheWrite = firstInt64(u.PromptCacheWriteTokens, u.CacheWriteTokens, u.CacheCreationInputTokens)
	}
	if prompt == nil && completion == nil && total == nil && cached == nil && cacheWrite == nil {
		return nil
	}
	return &usageInfo{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: total,
		CachedTokens: cached, CacheWriteTokens: cacheWrite}
}

func firstInt64(values ...*int64) *int64 {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func usageFromJSON(data []byte) *usageInfo {
	var env struct {
		Usage *usagePayload `json:"usage"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return nil
	}
	return convertUsage(env.Usage)
}

func imageUsageFromJSON(data []byte) (*int64, *usageInfo) {
	var env struct {
		Usage *usagePayload   `json:"usage"`
		Data  json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, nil
	}
	var imageCount *int64
	if len(env.Data) > 0 {
		var items []json.RawMessage
		if json.Unmarshal(env.Data, &items) == nil {
			n := int64(len(items))
			imageCount = &n
		}
	}
	return imageCount, convertUsage(env.Usage)
}

// usageFromSSELine extracts a usage object from one SSE "data:" line. It only
// returns non-nil when the chunk actually carries a usable usage object.
func usageFromSSELine(line []byte) *usageInfo {
	line = bytes.TrimSpace(line)
	if !bytes.HasPrefix(line, []byte("data:")) {
		return nil
	}
	data := bytes.TrimSpace(line[len("data:"):])
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return nil
	}
	return usageFromJSON(data)
}

func (t *relayTrace) applyUsage(usage *usageInfo) {
	if usage == nil {
		return
	}
	if usage.PromptTokens != nil {
		t.log.PromptTokens = usage.PromptTokens
	}
	if usage.CompletionTokens != nil {
		t.log.CompletionTokens = usage.CompletionTokens
	}
	if usage.TotalTokens != nil {
		t.log.TotalTokens = usage.TotalTokens
	}
	if usage.CachedTokens != nil {
		t.log.CachedTokens = usage.CachedTokens
	}
	if usage.CacheWriteTokens != nil {
		t.log.CacheWriteTokens = usage.CacheWriteTokens
	}
}
