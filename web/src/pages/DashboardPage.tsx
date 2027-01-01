import { useEffect, useState } from "react";
import {
  Activity,
  Coins,
  Database,
  Image,
  MessageSquare,
  RefreshCw,
  ShieldCheck,
  Timer,
  TrendingUp,
} from "lucide-react";
import {
  api,
  type CalendarStatsResult,
  type StatByKey,
  type StatByModel,
  type StatsResult,
} from "../api";
import {
  cacheHitRate,
  cacheInputBreakdown,
  errorMessage,
  formatDuration,
  formatNumber,
  formatTokenCount,
  successRate,
} from "../utils";
import { CopyButton, EmptyState, PageHeader, Spinner } from "../components/ui";
import { UsageTrendChart } from "../components/UsageTrendChart";
import { YearActivityPanel, type ActivitySelection } from "../components/YearActivityPanel";
import { useAuth } from "../auth";
import { useCurrency } from "../currency";

const ranges = [
  { value: 1, label: "今日" },
  { value: 7, label: "近 7 天" },
  { value: 30, label: "近 30 天" },
  { value: 90, label: "近 90 天" },
  { value: 366, label: "最近一年" },
  { value: 365, label: "按年" },
];

function emptyTotals() {
  return {
    requests: 0,
    success: 0,
    failed: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    total_tokens: 0,
    cached_tokens: 0,
    cache_write_tokens: 0,
    images: 0,
    estimated_cost_usd: 0,
    avg_first_token_ms: undefined as number | undefined,
  };
}

function trendSubtitle(days: number, granularity: string, year: number): string {
  if (days === 366) return "最近一年按天 · 各指标独立缩放";
  if (granularity === "hour") return "今日按小时 · 各指标独立缩放";
  if (granularity === "month") return `${year} 年按月 · 各指标独立缩放`;
  return `近 ${days} 天按天 · 各指标独立缩放`;
}

export function DashboardPage() {
  const { state: authState } = useAuth();
  const { formatCost } = useCurrency();
  const currentYear = new Date().getFullYear();
  const [days, setDays] = useState(1);
  const [selectedYear, setSelectedYear] = useState(currentYear);
  const [activitySelection, setActivitySelection] = useState<ActivitySelection>("recent");
  const [availableYears, setAvailableYears] = useState<number[]>([currentYear]);
  const [stats, setStats] = useState<StatsResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState("");
  const [calendar, setCalendar] = useState<CalendarStatsResult | null>(null);
  const [calendarLoading, setCalendarLoading] = useState(true);
  const [calendarError, setCalendarError] = useState("");
  const [calendarReloadKey, setCalendarReloadKey] = useState(0);

  const load = async (selectedDays: number, silent = false) => {
    if (silent) setRefreshing(true);
    else setLoading(true);
    setError("");
    try {
      let path = "";
      if (selectedDays === 366) {
        path = "/api/stats?range=recent";
      } else {
        const query = new URLSearchParams({ days: String(selectedDays) });
        if (selectedDays === 365) query.set("year", String(selectedYear));
        path = `/api/stats?${query.toString()}`;
      }
      const data = await api.get<StatsResult>(path);
      setStats(data);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  };

  useEffect(() => {
    void load(days);
  }, [days, days === 365 ? selectedYear : 0]);

  useEffect(() => {
    let active = true;
    setCalendarLoading(true);
    setCalendarError("");
    const path =
      activitySelection === "recent"
        ? "/api/stats/calendar?range=recent"
        : `/api/stats/calendar?year=${activitySelection}`;
    api
      .get<CalendarStatsResult>(path)
      .then((data) => {
        if (!active) return;
        setCalendar(data);
        setAvailableYears(
          Array.from(new Set([...(data.available_years ?? []), data.year, new Date().getFullYear()])).sort(
            (a, b) => b - a,
          ),
        );
      })
      .catch((err) => {
        if (!active) return;
        setCalendar(null);
        setCalendarError(errorMessage(err));
      })
      .finally(() => {
        if (active) setCalendarLoading(false);
      });
    return () => {
      active = false;
    };
  }, [activitySelection, calendarReloadKey]);

  const handleActivitySelectionChange = (selection: ActivitySelection) => {
    setActivitySelection(selection);
    if (typeof selection === "number") setSelectedYear(selection);
  };

  const series = stats?.series ?? [];
  const granularity = stats?.granularity ?? (days === 1 ? "hour" : days === 365 ? "month" : "day");
  const totals = stats?.totals ?? emptyTotals();
  const cache = cacheInputBreakdown(totals);
  const trendYears = Array.from(new Set([...availableYears, selectedYear])).sort((a, b) => b - a);
  const baseURL = `${window.location.origin}/v1`;
  const internalBaseURL = authState?.internal_api_base_url?.trim();

  return (
    <div className="page">
      <PageHeader
        title="总览"
        description="请求、Token、估算费用与首 Token 延迟一目了然。统计只覆盖已完成的请求，按网关本地时区切分自然日。"
        actions={
          <>
            <div className="segmented" role="group" aria-label="统计范围">
              {ranges.map((item) => (
                <button
                  key={item.value}
                  type="button"
                  className={days === item.value ? "active" : ""}
                  aria-pressed={days === item.value}
                  onClick={() => setDays(item.value)}
                >
                  {item.label}
                </button>
              ))}
            </div>
            {days === 365 && (
              <select
                className="text-input select-input dashboard-year-select"
                aria-label="选择统计年份"
                value={selectedYear}
                onChange={(event) => setSelectedYear(Number(event.target.value))}
              >
                {trendYears.map((year) => (
                  <option key={year} value={year}>{year} 年</option>
                ))}
              </select>
            )}
            <button
              type="button"
              className="btn btn-secondary btn-icon"
              onClick={() => {
                void load(days, true);
                setCalendarReloadKey((value) => value + 1);
              }}
              disabled={loading || refreshing}
              title="刷新统计"
              aria-label="刷新统计"
            >
              {refreshing ? <Spinner size={17} /> : <RefreshCw size={17} />}
            </button>
          </>
        }
      />

      {error && (
        <div className="notice notice-danger inline-error">
          <span>{error}</span>
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => void load(days)}>
            重新加载
          </button>
        </div>
      )}

      <div className="quick-start">
        <div className="quick-start-main">
          <div className="quick-icon">
            <Activity size={19} />
          </div>
          <div className="quick-addresses">
            <div className="quick-address-item">
              <span className="quick-tag" title={internalBaseURL ? "当前访问入口" : "OpenAI 兼容入口"}>
                {internalBaseURL ? "当前" : "API"}
              </span>
              <code title={baseURL}>{baseURL}</code>
              <CopyButton
                text={baseURL}
                iconOnly
                label={internalBaseURL ? "复制当前地址" : "复制地址"}
                className="icon-btn small quick-copy-btn"
              />
            </div>
            {internalBaseURL && (
              <div className="quick-address-item">
                <span className="quick-tag internal" title="内网 API 入口">内网</span>
                <code title={internalBaseURL}>{internalBaseURL}</code>
                <CopyButton
                  text={internalBaseURL}
                  iconOnly
                  label="复制内网地址"
                  className="icon-btn small quick-copy-btn"
                />
              </div>
            )}
          </div>
        </div>
        <div className="quick-endpoints">
          <span title="POST /v1/chat/completions & /v1/images/generations & /v1/images/edits">
            <b>POST</b> /chat/completions · /images/generations · /images/edits
          </span>
          <span title="GET /v1/models">
            <b>GET</b> /models
          </span>
        </div>
      </div>

      {stats?.imported && stats.imported.requests > 0 && (
        <div className="imported-usage-note">
          <Database size={15} />
          当前范围包含历史导入用量：{formatNumber(stats.imported.requests)} 次请求 · {formatTokenCount(stats.imported.total_tokens)} tokens（不写入请求记录，按成功请求计入）
        </div>
      )}

      {loading && !stats ? (
        <div className="loading-screen">
          <Spinner size={26} />
          <span>正在整理统计数据…</span>
        </div>
      ) : (
        <>
          <section className="stat-cards" aria-label="关键指标">
            <div className="stat-card">
              <div className="stat-icon violet"><TrendingUp size={19} /></div>
              <div className="stat-label">Token 总量</div>
              <div className="stat-value" title={`${formatNumber(totals.total_tokens)} tokens`}>
                {formatTokenCount(totals.total_tokens)}
              </div>
              <div className="stat-foot">
                输入 {formatTokenCount(totals.prompt_tokens)} · 输出 {formatTokenCount(totals.completion_tokens)}
              </div>
            </div>
            <div className="stat-card">
              <div className="stat-icon green"><Database size={19} /></div>
              <div className="stat-label">缓存率</div>
              <div className="stat-value">{cacheHitRate(totals)}</div>
              <div
                className="stat-foot"
                title={`缓存读取 ${formatNumber(cache.cacheRead)} / (未缓存输入 ${formatNumber(cache.uncachedInput)} + 缓存读取 ${formatNumber(cache.cacheRead)} + 缓存写入 ${formatNumber(cache.cacheWrite)}) tokens`}
              >
                缓存读取 {formatTokenCount(cache.cacheRead)} / 总输入 {formatTokenCount(cache.totalInput)}
              </div>
            </div>
            <div className="stat-card">
              <div className="stat-icon blue"><MessageSquare size={19} /></div>
              <div className="stat-label">请求总数</div>
              <div className="stat-value">{formatNumber(totals.requests)}</div>
              <div className="stat-foot">成功 {formatNumber(totals.success)} · 失败 {formatNumber(totals.failed)}</div>
            </div>
            <div className="stat-card">
              <div className="stat-icon amber"><Image size={19} /></div>
              <div className="stat-label">图片输出</div>
              <div className="stat-value">{formatNumber(totals.images)}</div>
              <div className="stat-foot">按上游返回条数</div>
            </div>
            <div className="stat-card">
              <div className="stat-icon green"><Coins size={19} /></div>
              <div className="stat-label">估算费用</div>
              <div className="stat-value" title={totals.estimated_cost_usd > 0 ? formatCost(totals.estimated_cost_usd, true) : undefined}>
                {formatCost(totals.estimated_cost_usd)}
              </div>
              <div className="stat-foot" title="按 models.dev 参考价估算，不代表实际账单">参考价估算 · 非账单</div>
            </div>
            <div className="stat-card">
              <div className="stat-icon violet"><Timer size={19} /></div>
              <div className="stat-label">平均首 Token</div>
              <div className="stat-value">
                {totals.avg_first_token_ms !== undefined ? formatDuration(totals.avg_first_token_ms) : "—"}
              </div>
              <div className="stat-foot" title="仅统计已收到首个 Token 的流式对话请求">仅流式请求</div>
            </div>
          </section>

          <section className="panel trend-panel">
            <div className="panel-head">
              <div className="panel-title-wrap">
                <span className="panel-icon"><TrendingUp size={18} /></span>
                <div>
                  <div className="panel-title">用量趋势</div>
                  <div className="panel-subtitle">{trendSubtitle(days, granularity, selectedYear)}</div>
                </div>
              </div>
            </div>
            <UsageTrendChart series={series} granularity={granularity} />
          </section>

          <YearActivityPanel
            selection={activitySelection}
            availableYears={availableYears}
            data={calendar}
            loading={calendarLoading}
            error={calendarError}
            onSelectionChange={handleActivitySelectionChange}
            onRetry={() => setCalendarReloadKey((value) => value + 1)}
          />

          <section className="dashboard-lower">
            <BreakdownTable title="按 API Key" subtitle="哪个 Key 用得多" rows={(stats?.by_key ?? []).slice(0, 8)} total={stats?.by_key.length ?? 0} />
            <ModelBreakdown rows={(stats?.by_model ?? []).slice(0, 8)} total={stats?.by_model.length ?? 0} />
          </section>

          {!stats?.totals.requests && (
            <div className="first-request-hint">
              <ShieldCheck size={18} />
              <div>
                <strong>还没有请求记录</strong>
                <span>在「API Key」创建一个 Key，在「上游」添加服务地址，再到「模型路由」绑定模型后，就可以开始调用。</span>
              </div>
            </div>
          )}
        </>
      )}
    </div>
  );
}

function BreakdownTable({
  title,
  subtitle,
  rows,
  total,
}: {
  title: string;
  subtitle: string;
  rows: StatByKey[];
  total: number;
}) {
  const { formatCost } = useCurrency();
  return (
    <div className="panel">
      <div className="panel-head">
        <div>
          <div className="panel-title">{title}</div>
          <div className="panel-subtitle">{subtitle}</div>
        </div>
        <span className="count-chip">{total} 个</span>
      </div>
      {rows.length === 0 ? (
        <EmptyState title="暂无用量" description="有请求完成后，这里会按 Key 汇总。" />
      ) : (
        <div className="table-wrap">
          <table className="data-table compact">
            <thead>
              <tr>
                <th>Key</th>
                <th className="num">请求</th>
                <th className="num">成功率</th>
                <th className="num">Token</th>
                <th className="num">缓存率</th>
                <th className="num">费用</th>
                <th className="num">图片</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row, index) => {
                const rowCache = cacheInputBreakdown(row);
                return (
                <tr key={row.key_id ?? `deleted-${index}`}>
                  <td>
                    <div className="cell-main">{row.key_name || "已删除的 Key"}</div>
                  </td>
                  <td className="num">{formatNumber(row.requests)}</td>
                  <td className="num">{row.requests ? successRate(row) : "—"}</td>
                  <td className="num" title={`${formatNumber(row.total_tokens)} tokens`}>
                    {formatTokenCount(row.total_tokens)}
                  </td>
                  <td
                    className="num"
                    title={`缓存读取 ${formatNumber(rowCache.cacheRead)} / (未缓存输入 ${formatNumber(rowCache.uncachedInput)} + 缓存读取 ${formatNumber(rowCache.cacheRead)} + 缓存写入 ${formatNumber(rowCache.cacheWrite)})`}
                  >
                    {cacheHitRate(row)}
                  </td>
                  <td className="num" title={row.estimated_cost_usd > 0 ? formatCost(row.estimated_cost_usd, true) : undefined}>
                    {formatCost(row.estimated_cost_usd)}
                  </td>
                  <td className="num">{formatNumber(row.images)}</td>
                </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function ModelBreakdown({ rows, total }: { rows: StatByModel[]; total: number }) {
  const { formatCost } = useCurrency();
  return (
    <div className="panel">
      <div className="panel-head">
        <div>
          <div className="panel-title">按模型</div>
          <div className="panel-subtitle">哪个模型消耗最多</div>
        </div>
        <span className="count-chip">{total} 个</span>
      </div>
      {rows.length === 0 ? (
        <EmptyState title="暂无模型用量" description="调用对话或图片接口后，这里会出现模型排行。" />
      ) : (
        <div className="table-wrap">
          <table className="data-table compact">
            <thead>
              <tr>
                <th>模型</th>
                <th>接口</th>
                <th className="num">请求</th>
                <th className="num">Token</th>
                <th className="num">首 Token</th>
                <th className="num">费用</th>
                <th className="num">图片</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={`${row.endpoint}-${row.model}`}>
                  <td>
                    <div className="cell-main mono">{row.model}</div>
                  </td>
                  <td>
                    <span className={`endpoint-tag endpoint-${row.endpoint.replace(".", "-")}`}>
                      {row.endpoint === "chat.completions"
                        ? "对话"
                        : row.endpoint === "images.generations"
                          ? "生图"
                          : row.endpoint === "images.edits"
                            ? "图片编辑"
                            : row.endpoint}
                    </span>
                  </td>
                  <td className="num">{formatNumber(row.requests)}</td>
                  <td className="num" title={`${formatNumber(row.total_tokens)} tokens`}>
                    {formatTokenCount(row.total_tokens)}
                  </td>
                  <td className="num">
                    {row.avg_first_token_ms !== undefined ? formatDuration(row.avg_first_token_ms) : "—"}
                  </td>
                  <td className="num" title={row.estimated_cost_usd > 0 ? formatCost(row.estimated_cost_usd, true) : undefined}>
                    {formatCost(row.estimated_cost_usd)}
                  </td>
                  <td className="num">{formatNumber(row.images)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
