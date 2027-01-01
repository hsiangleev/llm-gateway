import { useEffect, useMemo, useState } from "react";
import type { StatSeries } from "../api";
import { cacheHitPercent, formatDayLabel, formatNumber, formatTokenCount } from "../utils";
import { useCurrency } from "../currency";

type MetricKey = "tokens" | "requests" | "cache" | "cost";

const metricOrder: MetricKey[] = ["tokens", "requests", "cache", "cost"];
const metricMeta: Record<MetricKey, { label: string; color: string; dashed?: boolean }> = {
  tokens: { label: "Token 总量", color: "#16a34a" },
  requests: { label: "请求数", color: "#7c3aed" },
  cache: { label: "缓存命中率", color: "#f59e0b", dashed: true },
  cost: { label: "估算费用", color: "#0284c7" },
};

const CHART_WIDTH = 960;
const CHART_HEIGHT = 224;
const PAD_LEFT = 28;
const PAD_RIGHT = 18;
const PAD_TOP = 12;
const PAD_BOTTOM = 26;

interface ChartPoint {
  x: number;
  y: number;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

// Monotone cubic Hermite interpolation keeps the joins smooth without
// overshooting below the baseline or above the local peaks.
function smoothPath(points: ChartPoint[]): string {
  if (points.length === 0) return "";
  if (points.length === 1) return `M${points[0].x.toFixed(1)} ${points[0].y.toFixed(1)}`;
  if (points.length === 2) {
    return `M${points[0].x.toFixed(1)} ${points[0].y.toFixed(1)} L${points[1].x.toFixed(1)} ${points[1].y.toFixed(1)}`;
  }
  const h: number[] = [];
  const delta: number[] = [];
  for (let index = 0; index < points.length - 1; index += 1) {
    const width = points[index + 1].x - points[index].x;
    h.push(width);
    delta.push(width === 0 ? 0 : (points[index + 1].y - points[index].y) / width);
  }
  const slopes = new Array<number>(points.length).fill(0);
  slopes[0] = delta[0];
  slopes[points.length - 1] = delta[delta.length - 1];
  for (let index = 1; index < points.length - 1; index += 1) {
    const before = delta[index - 1];
    const after = delta[index];
    if (before * after <= 0) {
      slopes[index] = 0;
    } else {
      const w1 = 2 * h[index] + h[index - 1];
      const w2 = h[index] + 2 * h[index - 1];
      slopes[index] = (w1 + w2) / (w1 / before + w2 / after);
    }
  }
  let path = `M${points[0].x.toFixed(1)} ${points[0].y.toFixed(1)}`;
  for (let index = 0; index < points.length - 1; index += 1) {
    const start = points[index];
    const end = points[index + 1];
    const width = h[index];
    const minY = Math.min(start.y, end.y);
    const maxY = Math.max(start.y, end.y);
    const cp1x = start.x + width / 3;
    const cp1y = clamp(start.y + (slopes[index] * width) / 3, minY, maxY);
    const cp2x = end.x - width / 3;
    const cp2y = clamp(end.y - (slopes[index + 1] * width) / 3, minY, maxY);
    path += ` C${cp1x.toFixed(1)} ${cp1y.toFixed(1)},${cp2x.toFixed(1)} ${cp2y.toFixed(1)},${end.x.toFixed(1)} ${end.y.toFixed(1)}`;
  }
  return path;
}

function metricValue(metric: MetricKey, point: StatSeries): number | null {
  switch (metric) {
    case "tokens":
      return point.total_tokens;
    case "requests":
      return point.requests;
    case "cache":
      // A bucket without input has a 0% hit rate so the line stays continuous
      // instead of leaving gaps between active hours/months.
      return cacheHitPercent(point) ?? 0;
    case "cost":
      return point.estimated_cost_usd ?? 0;
  }
}

function formatMetric(metric: MetricKey, value: number, formatCost: (usd: number) => string): string {
  switch (metric) {
    case "tokens":
      return formatTokenCount(value);
    case "requests":
      return formatNumber(value);
    case "cache":
      return `${value.toFixed(1)}%`;
    case "cost":
      return formatCost(value);
  }
}

function bucketLabel(day: string, granularity: string): string {
  if (granularity === "hour") return day.slice(11, 16);
  if (granularity === "month") return `${Number(day.slice(5, 7))}月`;
  return formatDayLabel(day);
}

export function UsageTrendChart({ series, granularity }: { series: StatSeries[]; granularity: string }) {
  const { formatCost } = useCurrency();
  const [visible, setVisible] = useState<Record<MetricKey, boolean>>({ tokens: true, requests: true, cache: true, cost: true });
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);
  const plotW = CHART_WIDTH - PAD_LEFT - PAD_RIGHT;
  const plotH = CHART_HEIGHT - PAD_TOP - PAD_BOTTOM;
  const step = series.length > 1 ? plotW / (series.length - 1) : 0;
  const xFor = (index: number) => (series.length > 1 ? PAD_LEFT + step * index : PAD_LEFT + plotW / 2);

  useEffect(() => {
    setHoverIndex(null);
  }, [series]);

  const maxima = useMemo<Record<MetricKey, number>>(
    () => ({
      tokens: Math.max(1, ...series.map((point) => point.total_tokens)),
      requests: Math.max(1, ...series.map((point) => point.requests)),
      cache: Math.max(
        100,
        ...series.map((point) => cacheHitPercent(point) ?? 0),
      ),
      cost: Math.max(1e-9, ...series.map((point) => point.estimated_cost_usd ?? 0)),
    }),
    [series],
  );

  const yFor = (metric: MetricKey, value: number) =>
    PAD_TOP + plotH - (Math.min(value, maxima[metric]) / Math.max(1e-9, maxima[metric])) * plotH;

  const paths = useMemo(() => {
    const result: Partial<Record<MetricKey, string>> = {};
    for (const metric of metricOrder) {
      const points: ChartPoint[] = [];
      series.forEach((point, index) => {
        const value = metricValue(metric, point);
        if (value === null) return;
        const x = series.length > 1 ? PAD_LEFT + step * index : PAD_LEFT + plotW / 2;
        const y = PAD_TOP + plotH - (Math.min(value, maxima[metric]) / Math.max(1e-9, maxima[metric])) * plotH;
        points.push({ x, y });
      });
      result[metric] = smoothPath(points);
    }
    return result;
  }, [series, maxima, plotW, plotH, step]);

  const visibleMetrics = metricOrder.filter((metric) => visible[metric]);
  const hasHidden = visibleMetrics.length !== metricOrder.length;
  const labelEvery = granularity === "hour" ? 4 : granularity === "month" ? 1 : Math.max(1, Math.ceil(series.length / 7));
  const hoveredPoint = hoverIndex !== null ? series[hoverIndex] : null;

  return (
    <div className="trend-toolbar-wrap">
      <div className="trend-toolbar">
        <div className="trend-legend" role="group" aria-label="趋势图指标">
          {metricOrder.map((metric) => (
            <button
              key={metric}
              type="button"
              className={`trend-legend-item${visible[metric] ? " active" : ""}`}
              aria-pressed={visible[metric]}
              onClick={() => setVisible((current) => ({ ...current, [metric]: !current[metric] }))}
            >
              <i style={{ background: metricMeta[metric].color }} />
              {metricMeta[metric].label}
            </button>
          ))}
        </div>
        {hasHidden && (
          <button
            type="button"
            className="trend-show-all"
            onClick={() => setVisible({ tokens: true, requests: true, cache: true, cost: true })}
          >
            全部显示
          </button>
        )}
      </div>
      <div className="trend-chart">
        <svg
          viewBox={`0 0 ${CHART_WIDTH} ${CHART_HEIGHT}`}
          role="img"
          aria-label="Token 总量、请求数、缓存命中率和估算费用趋势图"
          onMouseLeave={() => setHoverIndex(null)}
        >
          {[0, 1, 2, 3].map((line) => {
            const y = PAD_TOP + (plotH / 3) * line;
            return (
              <line
                key={line}
                x1={PAD_LEFT}
                x2={CHART_WIDTH - PAD_RIGHT}
                y1={y}
                y2={y}
                className="trend-grid-line"
              />
            );
          })}
          {visibleMetrics.map((metric) => (
            <g key={metric}>
              {paths[metric] && (
                <path
                  d={paths[metric]}
                  fill="none"
                  stroke={metricMeta[metric].color}
                  strokeWidth={1.4}
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  strokeDasharray={metricMeta[metric].dashed ? "5 4" : undefined}
                  className="trend-line"
                />
              )}
              {series.map((point, index) => {
                const value = metricValue(metric, point);
                if (value === null) return null;
                return (
                  <circle
                    key={`${metric}-${point.day}`}
                    cx={xFor(index)}
                    cy={yFor(metric, value)}
                    r={hoverIndex === index ? 3.8 : 1.9}
                    fill={metricMeta[metric].color}
                    stroke="#fff"
                    strokeWidth={1.2}
                    className="trend-dot"
                  />
                );
              })}
            </g>
          ))}
          {series.map((point, index) => {
            if (index % labelEvery !== 0 && index !== series.length - 1) return null;
            return (
              <text key={`label-${point.day}`} x={xFor(index)} y={CHART_HEIGHT - 8} textAnchor="middle" className="chart-axis-text">
                {bucketLabel(point.day, granularity)}
              </text>
            );
          })}
          {hoverIndex !== null && (
            <line
              x1={xFor(hoverIndex)}
              x2={xFor(hoverIndex)}
              y1={PAD_TOP}
              y2={PAD_TOP + plotH}
              className="trend-guide"
            />
          )}
          {series.map((point, index) => {
            const left = index === 0 ? PAD_LEFT : (xFor(index - 1) + xFor(index)) / 2;
            const right = index === series.length - 1 ? CHART_WIDTH - PAD_RIGHT : (xFor(index) + xFor(index + 1)) / 2;
            return (
              <rect
                key={`hit-${point.day}`}
                x={left}
                y={PAD_TOP}
                width={Math.max(1, right - left)}
                height={plotH}
                className="trend-hit"
                onPointerEnter={() => setHoverIndex(index)}
                onPointerDown={() => setHoverIndex(index)}
              />
            );
          })}
        </svg>
        {visibleMetrics.length === 0 && <div className="trend-empty">请选择至少一个指标</div>}
        {hoveredPoint && visibleMetrics.length > 0 && hoverIndex !== null && (
          <div
            className="trend-tooltip"
            role="tooltip"
            style={{ left: `${Math.min(86, Math.max(14, (xFor(hoverIndex) / CHART_WIDTH) * 100))}%` }}
          >
            <div className="trend-tooltip-title">{bucketLabel(hoveredPoint.day, granularity)}</div>
            {visibleMetrics.map((metric) => {
              const value = metricValue(metric, hoveredPoint);
              if (value === null) return null;
              return (
                <div key={metric} className="trend-tooltip-row">
                  <span>
                    <i style={{ background: metricMeta[metric].color }} />
                    {metricMeta[metric].label}
                  </span>
                  <strong>{formatMetric(metric, value, formatCost)}</strong>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
