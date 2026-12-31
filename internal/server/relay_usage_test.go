package server

import (
	"testing"

	"llm-gateway/internal/store"
)

func TestUsageParsesCacheReadAndWriteTokens(t *testing.T) {
	cases := []struct {
		name      string
		payload   string
		wantRead  int64
		wantWrite int64
	}{
		{
			name:      "openai cached details",
			payload:   `{"usage":{"prompt_tokens":1000,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":300,"cache_write_tokens":50}}}`,
			wantRead:  300,
			wantWrite: 50,
		},
		{
			name:      "deepseek and workbuddy top-level fields",
			payload:   `{"usage":{"prompt_tokens":1000,"completion_tokens":20,"prompt_cache_hit_tokens":700,"prompt_cache_write_tokens":100}}`,
			wantRead:  700,
			wantWrite: 100,
		},
		{
			name:      "anthropic-style cache creation name",
			payload:   `{"usage":{"input_tokens":900,"output_tokens":20,"cache_read_input_tokens":100,"cache_creation_input_tokens":40}}`,
			wantRead:  100,
			wantWrite: 40,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			usage := usageFromJSON([]byte(tc.payload))
			if usage == nil || usage.CachedTokens == nil || *usage.CachedTokens != tc.wantRead ||
				usage.CacheWriteTokens == nil || *usage.CacheWriteTokens != tc.wantWrite {
				t.Fatalf("unexpected parsed usage: %+v", usage)
			}
			trace := &relayTrace{log: &store.RequestLog{}}
			trace.applyUsage(usage)
			if trace.log.CachedTokens == nil || *trace.log.CachedTokens != tc.wantRead ||
				trace.log.CacheWriteTokens == nil || *trace.log.CacheWriteTokens != tc.wantWrite {
				t.Fatalf("usage was not applied to request log: %+v", trace.log)
			}
		})
	}
}
