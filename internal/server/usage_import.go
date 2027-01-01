package server

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"llm-gateway/internal/store"
)

const (
	maxUsageImportBytes     = 32 << 20
	maxUsageArchiveEntries  = 200
	maxUsageImportChunks    = 60
	maxUsageChunkCompressed = 16 << 20
	maxUsageChunkRaw        = 128 << 20
	maxUsageImportRows      = 200_000
	maxUsageImportBuckets   = 500_000
)

type usageBadgeIndex struct {
	V           int                        `json:"v"`
	Device      string                     `json:"device"`
	Label       string                     `json:"label"`
	GeneratedAt int64                      `json:"generatedAt"`
	InstanceID  string                     `json:"instanceId"`
	Chunks      map[string]usageBadgeChunk `json:"chunks"`
}

type usageBadgeChunk struct {
	Key    string `json:"key"`
	Path   string `json:"path"`
	From   string `json:"from"`
	To     string `json:"to"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	Rows   int    `json:"rows"`
	At     int64  `json:"at"`
}

type usageBadgeRow struct {
	Date      string                     `json:"date"`
	SessionID string                     `json:"sessionId"`
	Routes    map[string]usageBadgeRoute `json:"routes"`
}

type usageBadgeRoute struct {
	Provider   string           `json:"provider"`
	Model      string           `json:"model"`
	Input      int64            `json:"input"`
	CacheRead  int64            `json:"cacheRead"`
	CacheWrite int64            `json:"cacheWrite"`
	Output     int64            `json:"output"`
	Requests   int64            `json:"requests"`
	Hourly     []usageBadgeHour `json:"hourly"`
}

type usageBadgeHour struct {
	Input      int64 `json:"input"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
	Output     int64 `json:"output"`
	Requests   int64 `json:"requests"`
}

type parsedUsageImport struct {
	Device           string
	Label            string
	InstanceID       string
	GeneratedAt      int64
	RowsCount        int64
	Requests         int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	CachedTokens     int64
	CacheWriteTokens int64
	StartDay         string
	EndDay           string
	Buckets          []store.UsageImportBucket
}

type usageBucketKey struct {
	day   string
	hour  int
	model string
}

type usageBucketAcc struct {
	requests     int64
	promptTokens int64
	completion   int64
	totalTokens  int64
	cached       int64
	cacheWrite   int64
	bucketMS     int64
}

func (s *Server) handleUsageImportsList(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	items, err := s.store.ListUsageImports(r.Context())
	if err != nil {
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleUsageImportCreate(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUsageImportBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if isBodyTooLarge(err) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "压缩包过大")
		} else {
			writeError(w, http.StatusBadRequest, "invalid_request", "无法读取上传内容")
		}
		return
	}
	hashBytes := sha256.Sum256(body)
	hash := hex.EncodeToString(hashBytes[:])
	existing, err := s.store.FindUsageImportByHash(r.Context(), hash)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if existing != nil {
		writeError(w, http.StatusConflict, "duplicate_usage_import",
			fmt.Sprintf("这个压缩包已经导入过（批次 #%d）；如需重新导入，请先删除原批次", existing.ID))
		return
	}
	parsed, err := parseUsageBadgeArchive(body, s.cfg.Timezone)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_usage_import", err.Error())
		return
	}
	filename := strings.TrimSpace(r.URL.Query().Get("filename"))
	if filename != "" {
		filename = path.Base(strings.ReplaceAll(filename, "\\", "/"))
	}
	item, err := s.store.CreateUsageImport(r.Context(), store.UsageImport{
		Format:           "usage-badge",
		Filename:         filename,
		Device:           parsed.Device,
		Label:            parsed.Label,
		InstanceID:       parsed.InstanceID,
		GeneratedAt:      parsed.GeneratedAt,
		RowsCount:        parsed.RowsCount,
		Requests:         parsed.Requests,
		PromptTokens:     parsed.PromptTokens,
		CompletionTokens: parsed.CompletionTokens,
		TotalTokens:      parsed.TotalTokens,
		CachedTokens:     parsed.CachedTokens,
		CacheWriteTokens: parsed.CacheWriteTokens,
		StartDay:         parsed.StartDay,
		EndDay:           parsed.EndDay,
		SourceHash:       hash,
	}, parsed.Buckets)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "duplicate_usage_import", "这个压缩包已经导入过")
			return
		}
		writeServerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"import": item})
}

func (s *Server) handleUsageImportDelete(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "无效的导入记录 ID")
		return
	}
	deleted, err := s.store.DeleteUsageImport(r.Context(), id)
	if err != nil {
		writeServerError(w, err)
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "not_found", "导入批次不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func parseUsageBadgeArchive(data []byte, loc *time.Location) (*parsedUsageImport, error) {
	if loc == nil {
		loc = time.Local
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("不是有效的 zip 压缩包")
	}
	if len(zr.File) > maxUsageArchiveEntries {
		return nil, fmt.Errorf("压缩包内文件数量过多")
	}
	files := make(map[string]*zip.File, len(zr.File))
	var indexFile *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := path.Base(f.Name)
		if base == "" {
			continue
		}
		if base == "index.json" {
			indexFile = f
		}
		if _, exists := files[base]; !exists {
			files[base] = f
		}
	}
	if indexFile == nil {
		return nil, fmt.Errorf("压缩包缺少 index.json")
	}
	indexRaw, err := readArchiveFile(indexFile, 1<<20)
	if err != nil {
		return nil, fmt.Errorf("读取 index.json 失败：%w", err)
	}
	var index usageBadgeIndex
	if err := json.Unmarshal(indexRaw, &index); err != nil {
		return nil, fmt.Errorf("index.json 格式错误")
	}
	if len(index.Chunks) == 0 {
		return nil, fmt.Errorf("index.json 中没有可导入的分片")
	}
	if len(index.Chunks) > maxUsageImportChunks {
		return nil, fmt.Errorf("分片数量超过限制")
	}
	result := &parsedUsageImport{
		Device: index.Device, Label: index.Label, InstanceID: index.InstanceID, GeneratedAt: index.GeneratedAt,
	}
	chunkKeys := make([]string, 0, len(index.Chunks))
	for key := range index.Chunks {
		chunkKeys = append(chunkKeys, key)
	}
	sort.Strings(chunkKeys)
	buckets := make(map[usageBucketKey]*usageBucketAcc)
	for _, key := range chunkKeys {
		chunk := index.Chunks[key]
		fileName := path.Base(strings.ReplaceAll(chunk.Path, "\\", "/"))
		if fileName == "" || fileName == "." {
			fileName = key + ".ndjson.zst"
		}
		zf, ok := files[fileName]
		if !ok {
			fileName = key + ".ndjson.zst"
			zf, ok = files[fileName]
		}
		if !ok {
			return nil, fmt.Errorf("压缩包缺少分片 %s", fileName)
		}
		compressed, err := readArchiveFile(zf, maxUsageChunkCompressed)
		if err != nil {
			return nil, fmt.Errorf("读取分片 %s 失败：%w", fileName, err)
		}
		if chunk.Bytes > 0 && int64(len(compressed)) != chunk.Bytes {
			return nil, fmt.Errorf("分片 %s 大小与 index.json 不一致", fileName)
		}
		if chunk.SHA256 != "" {
			sum := sha256.Sum256(compressed)
			if !strings.EqualFold(hex.EncodeToString(sum[:]), chunk.SHA256) {
				return nil, fmt.Errorf("分片 %s 校验失败（sha256 不一致）", fileName)
			}
		}
		decoder, err := zstd.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return nil, fmt.Errorf("分片 %s 不是有效的 zstd 数据", fileName)
		}
		raw, readErr := io.ReadAll(io.LimitReader(decoder, maxUsageChunkRaw+1))
		decoder.Close()
		if readErr != nil {
			return nil, fmt.Errorf("解压分片 %s 失败：%w", fileName, readErr)
		}
		if len(raw) > maxUsageChunkRaw {
			return nil, fmt.Errorf("分片 %s 解压后过大", fileName)
		}
		rows, err := parseUsageBadgeChunk(raw, loc, buckets, result)
		if err != nil {
			return nil, fmt.Errorf("%s：%w", fileName, err)
		}
		if chunk.Rows > 0 && rows != chunk.Rows {
			return nil, fmt.Errorf("分片 %s 的行数与 index.json 不一致", fileName)
		}
		if result.RowsCount+int64(rows) > maxUsageImportRows {
			return nil, fmt.Errorf("导入行数超过限制")
		}
		result.RowsCount += int64(rows)
		if len(buckets) > maxUsageImportBuckets {
			return nil, fmt.Errorf("导入小时桶数量超过限制")
		}
	}
	for key, acc := range buckets {
		if acc.requests == 0 && acc.totalTokens == 0 {
			continue
		}
		result.Buckets = append(result.Buckets, store.UsageImportBucket{
			BucketMS:         acc.bucketMS,
			Day:              key.day,
			Endpoint:         "chat.completions",
			Model:            key.model,
			Requests:         acc.requests,
			PromptTokens:     acc.promptTokens,
			CompletionTokens: acc.completion,
			TotalTokens:      acc.totalTokens,
			CachedTokens:     acc.cached,
			CacheWriteTokens: acc.cacheWrite,
		})
	}
	sort.SliceStable(result.Buckets, func(i, j int) bool {
		if result.Buckets[i].BucketMS != result.Buckets[j].BucketMS {
			return result.Buckets[i].BucketMS < result.Buckets[j].BucketMS
		}
		return result.Buckets[i].Model < result.Buckets[j].Model
	})
	if result.StartDay == "" || result.EndDay == "" || len(result.Buckets) == 0 {
		return nil, fmt.Errorf("没有找到有效的用量数据")
	}
	return result, nil
}

func readArchiveFile(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("文件过大")
	}
	return data, nil
}

func parseUsageBadgeChunk(raw []byte, loc *time.Location, buckets map[usageBucketKey]*usageBucketAcc,
	result *parsedUsageImport) (int, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	lineNo := 0
	rows := 0
	for scanner.Scan() {
		lineNo++
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var row usageBadgeRow
		if err := json.Unmarshal(line, &row); err != nil {
			return 0, fmt.Errorf("第 %d 行不是有效的 JSON", lineNo)
		}
		if row.Date == "" {
			// Header line such as {"v":1,"device":"company"}.
			continue
		}
		dayTime, err := time.ParseInLocation("2006-01-02", row.Date, loc)
		if err != nil {
			return 0, fmt.Errorf("第 %d 行日期无效", lineNo)
		}
		day := dayTime.Format("2006-01-02")
		rows++
		if result.StartDay == "" || day < result.StartDay {
			result.StartDay = day
		}
		if day > result.EndDay {
			result.EndDay = day
		}
		for routeKey, route := range row.Routes {
			model := strings.TrimSpace(route.Model)
			if parts := strings.SplitN(routeKey, "|", 2); len(parts) == 2 && model == "" {
				model = strings.TrimSpace(parts[1])
			}
			if model == "" {
				return 0, fmt.Errorf("第 %d 行存在空模型名", lineNo)
			}
			if route.Requests < 0 || route.Input < 0 || route.CacheRead < 0 || route.CacheWrite < 0 || route.Output < 0 {
				return 0, fmt.Errorf("第 %d 行存在负数用量", lineNo)
			}
			if len(route.Hourly) != 0 && len(route.Hourly) != 24 {
				return 0, fmt.Errorf("第 %d 行小时数据不是 24 个桶", lineNo)
			}
			var hReq, hIn, hCR, hCW, hOut int64
			for _, h := range route.Hourly {
				if h.Requests < 0 || h.Input < 0 || h.CacheRead < 0 || h.CacheWrite < 0 || h.Output < 0 {
					return 0, fmt.Errorf("第 %d 行小时数据存在负数用量", lineNo)
				}
				hReq += h.Requests
				hIn += h.Input
				hCR += h.CacheRead
				hCW += h.CacheWrite
				hOut += h.Output
			}
			if len(route.Hourly) == 0 && (route.Requests != 0 || route.Input != 0 || route.CacheRead != 0 || route.CacheWrite != 0 || route.Output != 0) {
				return 0, fmt.Errorf("第 %d 行缺少小时数据", lineNo)
			}
			if len(route.Hourly) > 0 && (hReq != route.Requests || hIn != route.Input || hCR != route.CacheRead || hCW != route.CacheWrite || hOut != route.Output) {
				return 0, fmt.Errorf("第 %d 行小时数据与汇总不一致", lineNo)
			}
			result.Requests += route.Requests
			prompt := route.Input + route.CacheRead
			result.PromptTokens += prompt
			result.CompletionTokens += route.Output
			result.TotalTokens += prompt + route.CacheWrite + route.Output
			result.CachedTokens += route.CacheRead
			result.CacheWriteTokens += route.CacheWrite
			for hour, h := range route.Hourly {
				if h.Requests == 0 && h.Input == 0 && h.CacheRead == 0 && h.CacheWrite == 0 && h.Output == 0 {
					continue
				}
				key := usageBucketKey{day: day, hour: hour, model: model}
				acc := buckets[key]
				if acc == nil {
					acc = &usageBucketAcc{bucketMS: time.Date(dayTime.Year(), dayTime.Month(), dayTime.Day(), hour, 0, 0, 0, loc).UnixMilli()}
					buckets[key] = acc
				}
				acc.requests += h.Requests
				hourPrompt := h.Input + h.CacheRead
				acc.promptTokens += hourPrompt
				acc.completion += h.Output
				acc.totalTokens += hourPrompt + h.CacheWrite + h.Output
				acc.cached += h.CacheRead
				acc.cacheWrite += h.CacheWrite
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, fmt.Errorf("读取分片数据失败：%w", err)
	}
	return rows, nil
}
