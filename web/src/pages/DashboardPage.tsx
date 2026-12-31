import { useEffect, useMemo, useState, type ReactNode } from "react";
import {
  Activity,
  BarChart3,
  Database,
  Image,
  MessageSquare,
  RefreshCw,
  ShieldCheck,
  TrendingUp,
} from "lucide-react";
import {
  api,
  type StatByKey,
  type StatByModel,
  type StatSeries,
  type StatsResult,
} from "../api";
import {
  cacheHitRate,
  errorMessage,
  formatCompact,
  formatDayLabel,
  formatNumber,
  formatTokenCount,
  successRate,
} from "../utils";
import { CopyButton, EmptyState, PageHeader, Spinner } from "../components/ui";
import { useAuth } from "../auth";

const ranges = [
  { value: 1, label: "今日" },
  { value: 7, label: "近 7 天" },
  { value: 30, label: "近 30 天" },
  { value: 90, label: "近 90 天" },
  { value: 365, label: "近一年" },
];

function loadingSeries(days: number): StatSeries[] {
  const result: StatSeries[] = [];
  for (let i = days - 1; i >= 0; i -= 1) {
    const date = new Date();
    date.setDate(date.getDate() - i);
    result.push({
      day: `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`,
      requests: 0,
      success: 0,
      failed: 0,
      prompt_tokens: 0,
      completion_tokens: 0,
      total_tokens: 0,
      cached_tokens: 0,
      images: 0,
    });
  }
  return result;
}

export function DashboardPage() {
  const { state: authState } = useAuth();
  const [days, setDays] = useState(1);
  const [stats, setStats] = useState<StatsResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState("");

  const load = async (selectedDays: number, silent = false) => {
    if (silent) setRefreshing(true);
    else setLoading(true);
    setError("");
    try {
      const data = await api.get<StatsResult>(`/api/stats?days=${selectedDays}`);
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
  }, [days]);

  const series = stats?.series ?? loadingSeries(days);
  const totals = stats?.totals ?? {
    requests: 0,
    success: 0,
    failed: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    total_tokens: 0,
    cached_tokens: 0,
    images: 0,
  };
  const baseURL = `${window.location.origin}/v1`;
  const internalBaseURL = authState?.internal_api_base_url?.trim();

  return (
    <div className="page">
      <PageHeader
        title="总览"
        description="请求、Token 与图片输出一目了然。统计只覆盖已完成的请求，按网关本地时区切分自然日。"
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
            <button
              type="button"
              className="btn btn-secondary btn-icon"
              onClick={() => void load(days, true)}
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
            <div className="quick-address-row">
              <div className="quick-address-copy">
                <div className="quick-label">{internalBaseURL ? "当前访问入口" : "OpenAI 兼容入口"}</div>
                <code>{baseURL}</code>
              </div>
              <CopyButton text={baseURL} label={internalBaseURL ? "复制当前地址" : "复制地址"} className="btn btn-secondary btn-sm" />
            </div>
            {internalBaseURL && (
              <div className="quick-address-row">
                <div className="quick-address-copy">
                  <div className="quick-label">内网 API 入口</div>
                  <code>{internalBaseURL}</code>
                </div>
                <CopyButton text={internalBaseURL} label="复制内网地址" className="btn btn-secondary btn-sm" />
              </div>
            )}
          </div>
        </div>
        <div className="quick-endpoints">
          <span><b>POST</b> /chat/completions</span>
          <span><b>POST</b> /images/generations</span>
          <span><b>POST</b> /images/edits</span>
          <span><b>GET</b> /models</span>
        </div>
      </div>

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
                title={`缓存 ${formatNumber(totals.cached_tokens)} / 输入 ${formatNumber(totals.prompt_tokens)} tokens`}
              >
                缓存命中 {formatTokenCount(totals.cached_tokens)} / 输入 {formatTokenCount(totals.prompt_tokens)}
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
              <div className="stat-foot">按上游返回的图片条数统计</div>
            </div>
          </section>

          <section className="charts-grid" aria-label="趋势">
            <ChartCard
              title="请求趋势"
              subtitle="每日成功与失败请求"
              icon={<BarChart3 size={18} />}
              legend={
                <>
                  <span><i className="dot success" />成功</span>
                  <span><i className="dot failed" />失败</span>
                </>
              }
            >
              <RequestsChart series={series} />
            </ChartCard>
            <ChartCard
              title="Token 用量"
              subtitle="输入与输出合计"
              icon={<TrendingUp size={18} />}
              legend={
                <>
                  <span><i className="dot token" />总 Token</span>
                  <span title={`${formatNumber(totals.prompt_tokens)} tokens`}>输入 {formatTokenCount(totals.prompt_tokens)}</span>
                  <span title={`${formatNumber(totals.completion_tokens)} tokens`}>输出 {formatTokenCount(totals.completion_tokens)}</span>
                </>
              }
            >
              <TokensChart series={series} />
            </ChartCard>
          </section>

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

function ChartCard({
  title,
  subtitle,
  icon,
  legend,
  children,
}: {
  title: string;
  subtitle: string;
  icon: ReactNode;
  legend: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="panel chart-card">
      <div className="panel-head">
        <div className="panel-title-wrap">
          <span className="panel-icon">{icon}</span>
          <div>
            <div className="panel-title">{title}</div>
            <div className="panel-subtitle">{subtitle}</div>
          </div>
        </div>
        <div className="chart-legend">{legend}</div>
      </div>
      <div className="chart-wrap">{children}</div>
    </div>
  );
}

const CHART_WIDTH = 640;
const CHART_HEIGHT = 236;
const PAD_LEFT = 48;
const PAD_RIGHT = 12;
const PAD_TOP = 12;
const PAD_BOTTOM = 34;

function axisValues(maxValue: number, count = 4): number[] {
  const max = Math.max(1, maxValue);
  return Array.from({ length: count }, (_, index) => Math.round((max / (count - 1)) * index));
}

function ChartFrame({
  series,
  max,
  formatAxis = formatCompact,
  children,
}: {
  series: StatSeries[];
  max: number;
  formatAxis?: (value: number) => string;
  children: ReactNode;
}) {
  const plotW = CHART_WIDTH - PAD_LEFT - PAD_RIGHT;
  const plotH = CHART_HEIGHT - PAD_TOP - PAD_BOTTOM;
  const ticks = axisValues(max).reverse();
  const labelEvery = Math.max(1, Math.ceil(series.length / 7));
  return (
    <svg viewBox={`0 0 ${CHART_WIDTH} ${CHART_HEIGHT}`} role="img" aria-label="每日趋势图">
      <defs>
        <linearGradient id="successBar" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#4f46e5" />
          <stop offset="100%" stopColor="#818cf8" />
        </linearGradient>
        <linearGradient id="tokenBar" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#0ea5e9" />
          <stop offset="100%" stopColor="#67e8f9" />
        </linearGradient>
      </defs>
      {ticks.map((value) => {
        const y = PAD_TOP + plotH - (value / Math.max(1, max)) * plotH;
        return (
          <g key={value}>
            <line x1={PAD_LEFT} x2={CHART_WIDTH - PAD_RIGHT} y1={y} y2={y} className="chart-grid" />
            <text x={PAD_LEFT - 9} y={y + 4} textAnchor="end" className="chart-axis-text">
              {formatAxis(value)}
            </text>
          </g>
        );
      })}
      {children}
      {series.map((item, index) => {
        if (index % labelEvery !== 0 && index !== series.length - 1) return null;
        const step = plotW / Math.max(1, series.length);
        const x = PAD_LEFT + step * index + step / 2;
        return (
          <text key={item.day} x={x} y={CHART_HEIGHT - 9} textAnchor="middle" className="chart-axis-text">
            {formatDayLabel(item.day)}
          </text>
        );
      })}
    </svg>
  );
}

function RequestsChart({ series }: { series: StatSeries[] }) {
  const max = useMemo(() => Math.max(1, ...series.map((item) => item.requests)), [series]);
  const plotW = CHART_WIDTH - PAD_LEFT - PAD_RIGHT;
  const plotH = CHART_HEIGHT - PAD_TOP - PAD_BOTTOM;
  const step = plotW / Math.max(1, series.length);
  const barWidth = Math.max(2, Math.min(22, step * 0.56));
  return (
    <ChartFrame series={series} max={max}>
      {series.map((item, index) => {
        const x = PAD_LEFT + step * index + (step - barWidth) / 2;
        const successH = (item.success / max) * plotH;
        const failedH = (item.failed / max) * plotH;
        const successY = PAD_TOP + plotH - successH;
        const failedY = successY - failedH;
        return (
          <g key={item.day}>
            <title>{`${item.day}：成功 ${item.success}，失败 ${item.failed}，共 ${item.requests} 次`}</title>
            <rect x={x} y={successY} width={barWidth} height={Math.max(0, successH)} rx={Math.min(4, barWidth / 2)} fill="url(#successBar)" />
            {item.failed > 0 && (
              <rect x={x} y={failedY} width={barWidth} height={Math.max(1, failedH)} rx={Math.min(4, barWidth / 2)} fill="#f87171" />
            )}
          </g>
        );
      })}
    </ChartFrame>
  );
}

function TokensChart({ series }: { series: StatSeries[] }) {
  const max = useMemo(() => Math.max(1, ...series.map((item) => item.total_tokens)), [series]);
  const plotW = CHART_WIDTH - PAD_LEFT - PAD_RIGHT;
  const plotH = CHART_HEIGHT - PAD_TOP - PAD_BOTTOM;
  const step = plotW / Math.max(1, series.length);
  const barWidth = Math.max(2, Math.min(22, step * 0.56));
  return (
    <ChartFrame series={series} max={max} formatAxis={formatTokenCount}>
      {series.map((item, index) => {
        const x = PAD_LEFT + step * index + (step - barWidth) / 2;
        const height = (item.total_tokens / max) * plotH;
        return (
          <g key={item.day}>
            <title>{`${item.day}：${formatNumber(item.total_tokens)} tokens（输入 ${formatNumber(item.prompt_tokens)}，输出 ${formatNumber(item.completion_tokens)}）`}</title>
            <rect x={x} y={PAD_TOP + plotH - height} width={barWidth} height={Math.max(1, height)} rx={Math.min(4, barWidth / 2)} fill="url(#tokenBar)" />
          </g>
        );
      })}
    </ChartFrame>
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
                <th className="num">图片</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row, index) => (
                <tr key={row.key_id ?? `deleted-${index}`}>
                  <td>
                    <div className="cell-main">{row.key_name || "已删除的 Key"}</div>
                  </td>
                  <td className="num">{formatNumber(row.requests)}</td>
                  <td className="num">{row.requests ? successRate(row) : "—"}</td>
                  <td className="num" title={`${formatNumber(row.total_tokens)} tokens`}>
                    {formatTokenCount(row.total_tokens)}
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

function ModelBreakdown({ rows, total }: { rows: StatByModel[]; total: number }) {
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
