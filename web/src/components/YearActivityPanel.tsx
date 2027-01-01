import { useEffect, useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { CalendarDays } from "lucide-react";
import type { CalendarStatsResult, StatSeries } from "../api";
import { Spinner } from "./ui";
import { cacheHitRate, formatNumber, formatTokenCount } from "../utils";

type ActivityMetric = "tokens" | "requests";
export type ActivitySelection = number | "recent";

interface YearActivityPanelProps {
  selection: ActivitySelection;
  availableYears: number[];
  data: CalendarStatsResult | null;
  loading: boolean;
  error: string;
  onSelectionChange: (selection: ActivitySelection) => void;
  onRetry: () => void;
}

interface HeatmapTooltip {
  day: string;
  left: number;
  top: number;
  placement: "above" | "below";
}

const DAY_MS = 86_400_000;
const TOOLTIP_WIDTH = 228;
const TOOLTIP_EDGE = 8;

function activityValue(metric: ActivityMetric, point?: StatSeries): number {
  if (!point) return 0;
  return metric === "tokens" ? point.total_tokens : point.requests;
}

function parseDayKey(day: string): number | null {
  const [year, month, date] = day.split("-").map(Number);
  if (!year || !month || !date) return null;
  return Date.UTC(year, month - 1, date);
}

function formatDayKey(utcMs: number): string {
  const date = new Date(utcMs);
  return `${date.getUTCFullYear()}-${String(date.getUTCMonth() + 1).padStart(2, "0")}-${String(date.getUTCDate()).padStart(2, "0")}`;
}

function activityDateLabel(day: string): string {
  const [year, month, date] = day.split("-").map(Number);
  if (!year || !month || !date) return day;
  const weekday = new Intl.DateTimeFormat("zh-CN", { weekday: "short", timeZone: "UTC" }).format(
    new Date(Date.UTC(year, month - 1, date)),
  );
  return `${day} ${weekday}`;
}

function heatLevel(value: number, max: number): number {
  if (value <= 0) return 0;
  return Math.min(4, Math.max(1, Math.ceil(Math.sqrt(value / Math.max(1, max)) * 4)));
}

export function YearActivityPanel({
  selection,
  availableYears,
  data,
  loading,
  error,
  onSelectionChange,
  onRetry,
}: YearActivityPanelProps) {
  const [metric, setMetric] = useState<ActivityMetric>("tokens");
  const [tooltip, setTooltip] = useState<HeatmapTooltip | null>(null);
  const recent = selection === "recent";
  const selectedYear = typeof selection === "number" ? selection : null;
  const series = data?.series ?? [];
  const seriesMap = useMemo(() => new Map(series.map((point) => [point.day, point])), [series]);
  const maxValue = useMemo(
    () => Math.max(1, ...series.map((point) => activityValue(metric, point))),
    [metric, series],
  );
  const total = useMemo(
    () => series.reduce((sum, point) => sum + activityValue(metric, point), 0),
    [metric, series],
  );
  const activeDays = useMemo(
    () => series.filter((point) => activityValue(metric, point) > 0).length,
    [metric, series],
  );

  const calendar = useMemo(() => {
    const empty = {
      cells: [] as Array<{ day: string | null; value: number; level: number }>,
      weeks: 0,
      months: [] as Array<{ label: string; week: number }>,
    };
    const dayKeys: string[] = [];
    if (recent) {
      const startMs = data?.start ? parseDayKey(data.start) : null;
      const endMs = data?.end ? parseDayKey(data.end) : null;
      if (startMs === null || endMs === null || endMs < startMs) return empty;
      const count = Math.min(400, Math.round((endMs - startMs) / DAY_MS) + 1);
      for (let i = 0; i < count; i += 1) dayKeys.push(formatDayKey(startMs + i * DAY_MS));
    } else if (selectedYear !== null) {
      const firstDayUTC = Date.UTC(selectedYear, 0, 1);
      const leap = (selectedYear % 4 === 0 && selectedYear % 100 !== 0) || selectedYear % 400 === 0;
      const daysInYear = leap ? 366 : 365;
      for (let i = 0; i < daysInYear; i += 1) dayKeys.push(formatDayKey(firstDayUTC + i * DAY_MS));
    }
    const firstMs = dayKeys.length > 0 ? parseDayKey(dayKeys[0]) : null;
    const lastMs = dayKeys.length > 0 ? parseDayKey(dayKeys[dayKeys.length - 1]) : null;
    if (firstMs === null || lastMs === null) return empty;
    const firstWeekday = (new Date(firstMs).getUTCDay() + 6) % 7;
    const cells: Array<{ day: string | null; value: number; level: number }> = [];
    for (let i = 0; i < firstWeekday; i += 1) cells.push({ day: null, value: 0, level: 0 });
    for (const day of dayKeys) {
      const value = activityValue(metric, seriesMap.get(day));
      cells.push({ day, value, level: heatLevel(value, maxValue) });
    }
    while (cells.length % 7 !== 0) cells.push({ day: null, value: 0, level: 0 });
    const weeks = cells.length / 7;
    const months: Array<{ label: string; week: number }> = [];
    const firstDate = new Date(firstMs);
    let cursor = Date.UTC(firstDate.getUTCFullYear(), firstDate.getUTCMonth(), 1);
    let guard = 0;
    while (cursor <= lastMs && guard < 24) {
      const monthStart = Math.max(cursor, firstMs);
      months.push({
        label: `${new Date(cursor).getUTCMonth() + 1}月`,
        week: Math.floor((firstWeekday + (monthStart - firstMs) / DAY_MS) / 7),
      });
      const date = new Date(cursor);
      cursor = Date.UTC(date.getUTCFullYear(), date.getUTCMonth() + 1, 1);
      guard += 1;
    }
    return { cells, weeks, months };
  }, [data?.end, data?.start, maxValue, metric, recent, selectedYear, seriesMap]);

  const currentYear = new Date().getFullYear();
  const years = Array.from(
    new Set([...availableYears, ...(selectedYear !== null ? [selectedYear] : []), currentYear]),
  ).sort((a, b) => b - a);
  const contentWidth = calendar.weeks * 12 + Math.max(0, calendar.weeks - 1) * 3;
  const totalLabel =
    metric === "tokens" ? `${formatTokenCount(total)} tokens` : `${formatNumber(total)} 次请求`;
  const periodLabel = recent ? "最近一年" : selectedYear !== null ? `${selectedYear} 年` : "";
  const hoveredPoint = tooltip ? seriesMap.get(tooltip.day) : undefined;

  useEffect(() => {
    setTooltip(null);
  }, [selection, data]);

  useEffect(() => {
    if (!tooltip) return;
    const hideTooltip = () => setTooltip(null);
    window.addEventListener("scroll", hideTooltip, true);
    window.addEventListener("resize", hideTooltip);
    return () => {
      window.removeEventListener("scroll", hideTooltip, true);
      window.removeEventListener("resize", hideTooltip);
    };
  }, [tooltip]);

  const showTooltip = (day: string, target: HTMLElement) => {
    const rect = target.getBoundingClientRect();
    const tooltipWidth = Math.min(TOOLTIP_WIDTH, window.innerWidth - TOOLTIP_EDGE * 2);
    const halfWidth = tooltipWidth / 2;
    const center = rect.left + rect.width / 2;
    const left = Math.min(window.innerWidth - TOOLTIP_EDGE - halfWidth, Math.max(TOOLTIP_EDGE + halfWidth, center));
    const placement = rect.top >= 160 ? "above" : "below";
    setTooltip({
      day,
      left,
      top: placement === "above" ? rect.top - 8 : rect.bottom + 8,
      placement,
    });
  };

  return (
    <section className="panel year-activity-panel">
      <div className="panel-head">
        <div className="panel-title-wrap">
          <span className="panel-icon"><CalendarDays size={18} /></span>
          <div>
            <div className="panel-title">年度活跃度</div>
            <div className="panel-subtitle">每格代表一天，颜色表示当日用量；默认展示最近一年，可切换历史年份</div>
          </div>
        </div>
        <div className="year-activity-controls">
          <select
            className="text-input select-input year-activity-select"
            aria-label="选择活跃度时间范围"
            value={recent ? "recent" : String(selection)}
            onChange={(event) =>
              onSelectionChange(event.target.value === "recent" ? "recent" : Number(event.target.value))
            }
          >
            <option value="recent">最近一年</option>
            {years.map((value) => (
              <option key={value} value={value}>{value} 年</option>
            ))}
          </select>
          <div className="segmented year-activity-metric" role="group" aria-label="年度活跃度指标">
            <button
              type="button"
              className={metric === "tokens" ? "active" : ""}
              aria-pressed={metric === "tokens"}
              onClick={() => setMetric("tokens")}
            >
              Token
            </button>
            <button
              type="button"
              className={metric === "requests" ? "active" : ""}
              aria-pressed={metric === "requests"}
              onClick={() => setMetric("requests")}
            >
              请求数
            </button>
          </div>
        </div>
      </div>
      {error ? (
        <div className="notice notice-danger inline-error year-activity-error">
          <span>{error}</span>
          <button type="button" className="btn btn-secondary btn-sm" onClick={onRetry}>重试</button>
        </div>
      ) : loading ? (
        <div className="loading-block"><Spinner /><span>正在整理年度活跃度…</span></div>
      ) : (
        <>
          <div className="year-activity-summary">
            {recent ? "最近一年" : "全年"} <strong>{totalLabel}</strong> · <strong>{formatNumber(activeDays)}</strong> 天有用量
          </div>
          <div className="heatmap-scroll">
            <div className="heatmap-content" style={{ width: contentWidth + 34 }}>
              <div className="heatmap-body">
                <div className="heatmap-weekdays" aria-hidden="true">
                  {["周一", "", "周三", "", "周五", "", ""].map((label, index) => (
                    <span key={`weekday-${index}`}>{label}</span>
                  ))}
                </div>
                <div className="heatmap-column">
                  <div
                    className="heatmap-months"
                    aria-hidden="true"
                    style={{ gridTemplateColumns: `repeat(${calendar.weeks}, 12px)` }}
                  >
                    {calendar.months.map((month) => (
                      <span key={`${month.label}-${month.week}`} style={{ gridColumnStart: month.week + 1, gridRow: 1 }}>
                        {month.label}
                      </span>
                    ))}
                  </div>
                  <div
                    className="heatmap-grid"
                    role="img"
                    aria-label={`${periodLabel}每日 ${metric === "tokens" ? "Token 用量" : "请求数"}`}
                    style={{ gridTemplateColumns: `repeat(${calendar.weeks}, 12px)` }}
                    onPointerLeave={() => setTooltip(null)}
                  >
                    {calendar.cells.map((cell, index) => (
                      <span
                        key={cell.day ?? `empty-${index}`}
                        className={`heatmap-cell${cell.day ? ` heat-level-${cell.level}` : ""}`}
                        data-day={cell.day ?? undefined}
                        onPointerEnter={cell.day ? (event) => showTooltip(cell.day!, event.currentTarget) : undefined}
                      />
                    ))}
                  </div>
                </div>
              </div>
            </div>
          </div>
          <div className="heatmap-footer">
            <span>颜色越深，表示当日用量越高</span>
            <span className="heatmap-scale" aria-hidden="true">
              少
              {[0, 1, 2, 3, 4].map((level) => (
                <i key={level} className={`heatmap-cell heat-level-${level}`} />
              ))}
              多
            </span>
          </div>
        </>
      )}
      {tooltip &&
        createPortal(
          <div
            id="year-activity-tooltip"
            className={`heatmap-tooltip heatmap-tooltip-${tooltip.placement}`}
            role="tooltip"
            style={{ left: tooltip.left, top: tooltip.top }}
          >
            <div className="heatmap-tooltip-title">{activityDateLabel(tooltip.day)}</div>
            <div className="heatmap-tooltip-row">
              <span><i style={{ background: "#16a34a" }} />Token 总量</span>
              <strong>{formatTokenCount(hoveredPoint?.total_tokens ?? 0)}</strong>
            </div>
            <div className="heatmap-tooltip-row">
              <span><i style={{ background: "#7c3aed" }} />请求数</span>
              <strong>{formatNumber(hoveredPoint?.requests ?? 0)}</strong>
            </div>
            <div className="heatmap-tooltip-row">
              <span><i style={{ background: "#f59e0b" }} />缓存命中率</span>
              <strong>{hoveredPoint ? cacheHitRate(hoveredPoint) : "—"}</strong>
            </div>
          </div>,
          document.body,
        )}
    </section>
  );
}
