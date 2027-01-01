import { ApiError, type Capability, type RequestLog } from "./api";

const numberFormatter = new Intl.NumberFormat("zh-CN");
const tokenFormatter = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 });
const dateTimeFormatter = new Intl.DateTimeFormat("zh-CN", {
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});
const dateTimeShortFormatter = new Intl.DateTimeFormat("zh-CN", {
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

export function formatNumber(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—";
  return numberFormatter.format(value);
}

export function formatTokenCount(value: number | null | undefined): string {
  if (value === null || value === undefined) return "—";
  return tokenFormatter.format(value);
}

export function formatDateTime(ms?: number | null): string {
  if (!ms) return "—";
  return dateTimeFormatter.format(new Date(ms));
}

export function formatDateTimeShort(ms?: number | null): string {
  if (!ms) return "—";
  return dateTimeShortFormatter.format(new Date(ms));
}

export function formatDuration(ms?: number | null): string {
  if (ms === null || ms === undefined) return "—";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 2 : 1)} s`;
  return `${Math.floor(ms / 60_000)} 分 ${Math.round((ms % 60_000) / 1000)} 秒`;
}

export function formatCostUSD(value?: number | null): string {
  if (!value || value <= 0) return "$0";
  if (value < 0.0001) return "<$0.0001";
  if (value < 0.01) return `$${value.toFixed(5)}`;
  if (value < 1) return `$${value.toFixed(4)}`;
  return `$${value.toFixed(2)}`;
}

export function formatRemaining(expiresAt?: number | null, now = Date.now()): string {
  if (!expiresAt) return "—";
  const remaining = expiresAt - now;
  if (remaining <= 0) return "已过期";
  const minutes = Math.floor(remaining / 60_000);
  if (minutes < 1) return "不到 1 分钟";
  if (minutes < 60) return `${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} 小时 ${minutes % 60} 分`;
  const days = Math.floor(hours / 24);
  return `${days} 天 ${hours % 24} 小时`;
}

export function formatBytes(value: number): string {
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`;
  return `${(value / 1024 / 1024).toFixed(1)} MB`;
}

export function formatDayLabel(day: string): string {
  const parts = day.split("-");
  if (parts.length !== 3) return day;
  return `${parts[1]}/${parts[2]}`;
}

export const capabilityLabels: Record<Capability, string> = {
  chat: "对话",
  images_generation: "生图",
  images_edits: "图片编辑",
};

export function capabilityLabel(value: string): string {
  return capabilityLabels[value as Capability] ?? value;
}

export const endpointOptions = [
  { value: "", label: "全部接口" },
  { value: "chat.completions", label: "对话" },
  { value: "images.generations", label: "生图" },
  { value: "images.edits", label: "图片编辑" },
  { value: "models.list", label: "模型列表" },
] as const;

export function endpointLabel(value: string): string {
  switch (value) {
    case "chat.completions":
      return "对话";
    case "images.generations":
      return "生图";
    case "images.edits":
      return "图片编辑";
    case "models.list":
      return "模型列表";
    default:
      return value || "—";
  }
}

export function statusLabel(value: RequestLog["status"]): string {
  switch (value) {
    case "success":
      return "成功";
    case "error":
      return "失败";
    case "canceled":
      return "已取消";
    case "pending":
      return "进行中";
    default:
      return value;
  }
}

export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) return error.message;
  if (error instanceof Error) return error.message;
  return "操作失败，请稍后重试";
}

export function successRate(values: { requests: number; success: number }): string {
  if (!values.requests) return "—";
  return `${((values.success / values.requests) * 100).toFixed(1)}%`;
}

export interface CacheUsage {
  prompt_tokens: number;
  cached_tokens: number;
  cache_write_tokens?: number;
}

// Upstream prompt_tokens includes cache reads; cache writes are reported
// separately by providers such as WorkBuddy. The denominator is therefore
// uncached input + cacheRead + cacheWrite.
export function cacheInputBreakdown(values: CacheUsage) {
  const cacheRead = Math.max(0, values.cached_tokens || 0);
  const cacheWrite = Math.max(0, values.cache_write_tokens || 0);
  const uncachedInput = Math.max(0, (values.prompt_tokens || 0) - cacheRead);
  return {
    cacheRead,
    cacheWrite,
    uncachedInput,
    totalInput: uncachedInput + cacheRead + cacheWrite,
  };
}

export function cacheHitPercent(values: CacheUsage): number | null {
  const breakdown = cacheInputBreakdown(values);
  if (breakdown.totalInput <= 0) return null;
  return (breakdown.cacheRead / breakdown.totalInput) * 100;
}

export function cacheHitRate(values: CacheUsage): string {
  const percent = cacheHitPercent(values);
  return percent === null ? "—" : `${percent.toFixed(1)}%`;
}

export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall through to the legacy path below.
  }
  try {
    const area = document.createElement("textarea");
    area.value = text;
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand("copy");
    area.remove();
    return ok;
  } catch {
    return false;
  }
}

export function shortUserAgent(value: string): string {
  if (!value) return "未知设备";
  return value.length > 110 ? `${value.slice(0, 110)}…` : value;
}

export function asTimestamp(value: string): number | undefined {
  if (!value) return undefined;
  const ms = new Date(value).getTime();
  return Number.isFinite(ms) ? ms : undefined;
}
