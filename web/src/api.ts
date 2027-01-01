export interface AuthState {
  authenticated: boolean;
  stage: "none" | "pending_totp" | "pending_setup" | "active";
  username?: string;
  version: string;
  totp_enabled: boolean;
  passkey_enabled: boolean;
  passkey_login_available: boolean;
  internal_api_base_url?: string;
  session_expires_at?: number;
  trust_expires_at?: number;
  recovery_codes_remaining: number;
  recovery_login?: boolean;
}

export interface SetupData {
  secret: string;
  otpauth_url: string;
  qr_data_url: string;
}

export interface ApiKeyInfo {
  id: number;
  name: string;
  prefix: string;
  enabled: boolean;
  created_at: number;
  updated_at: number;
  last_used_at?: number;
}

export interface ChannelInfo {
  id: number;
  name: string;
  base_url: string;
  api_key_hint: string;
  has_api_key: boolean;
  enabled: boolean;
  inject_stream_usage: boolean;
  pricing_provider: string;
  created_at: number;
  updated_at: number;
  route_count: number;
}

export type Capability = "chat" | "images_generation" | "images_edits";

export interface RouteInfo {
  id: number;
  alias: string;
  capability: Capability;
  upstream_model: string;
  channel_id: number;
  channel_name: string;
  channel_enabled: boolean;
  priority: number;
  enabled: boolean;
  created_at: number;
  updated_at: number;
}

export interface AttemptLog {
  id: number;
  request_id: string;
  attempt_no: number;
  channel_id?: number;
  channel_name: string;
  upstream_model: string;
  priority: number;
  started_at: number;
  latency_ms: number;
  status_code: number;
  outcome: "success" | "error" | "timeout" | "canceled" | string;
  error_code: string;
  error_message: string;
}

export interface RequestLog {
  id: number;
  created_at: number;
  completed_at?: number;
  usage_day: string;
  request_id: string;
  api_key_id?: number;
  key_name: string;
  endpoint: string;
  external_model: string;
  capability: string;
  status: "pending" | "success" | "error" | "canceled" | string;
  status_code: number;
  error_code: string;
  error_message: string;
  latency_ms: number;
  first_token_ms?: number;
  is_stream: boolean;
  prompt_tokens?: number;
  completion_tokens?: number;
  total_tokens?: number;
  cached_tokens?: number;
  cache_write_tokens?: number;
  image_count?: number;
  selected_channel_id?: number;
  selected_channel_name: string;
  selected_upstream_model: string;
  client_ip: string;
  request_bytes: number;
  response_bytes: number;
  estimated_cost_usd: number;
  attempts?: AttemptLog[];
}

export interface LogListResponse {
  items: RequestLog[];
  total: number;
  page: number;
  page_size: number;
  page_count: number;
}

export interface StatValues {
  requests: number;
  success: number;
  failed: number;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  cached_tokens: number;
  cache_write_tokens: number;
  images: number;
  estimated_cost_usd: number;
  avg_first_token_ms?: number;
}

export interface PricingStatus {
  source: string;
  source_url: string;
  synced_at: number;
  provider_count: number;
  model_count: number;
  status: string;
  error: string;
  currency: string;
  unpriced_models: string[];
  usd_cny_rate: number;
  fx_source: string;
  fx_synced_at: number;
  fx_error: string;
}

export interface PricingTimeRule {
  id: number;
  name: string;
  model: string;
  weekdays: number;
  start_minute: number;
  end_minute: number;
  all_day: boolean;
  start_date: string;
  end_date: string;
  holiday: boolean;
  exclude_adjusted: boolean;
  multiplier: number;
  enabled: boolean;
  created_at: number;
  updated_at: number;
}

export interface ResolvedModelPrice {
  model: string;
  provider: string;
  display_name: string;
  input_per_million: number;
  output_per_million: number;
  cache_read_per_million: number;
  cache_write_per_million: number;
  currency: string;
  synced_at: number;
}

export interface PricingModelsResponse {
  items: ResolvedModelPrice[];
  total: number;
  page: number;
  page_size: number;
  page_count: number;
}

export interface StatSeries extends StatValues {
  day: string;
}

export interface StatByKey extends StatValues {
  key_id?: number;
  key_name: string;
}

export interface StatByModel extends StatValues {
  model: string;
  endpoint: string;
}

export interface StatByEndpoint extends StatValues {
  endpoint: string;
}

export interface StatsResult {
  from_ms: number;
  to_ms: number;
  granularity: "hour" | "day" | "month";
  year?: number;
  totals: StatValues;
  imported?: StatValues;
  series: StatSeries[];
  by_key: StatByKey[];
  by_model: StatByModel[];
  by_endpoint: StatByEndpoint[];
}

export interface CalendarStatsResult {
  range?: string;
  year: number;
  start?: string;
  end?: string;
  available_years: number[];
  series: StatSeries[];
}

export interface UsageImportBatch {
  id: number;
  format: string;
  filename: string;
  device: string;
  label: string;
  instance_id: string;
  generated_at: number;
  rows_count: number;
  requests: number;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  cached_tokens: number;
  cache_write_tokens: number;
  start_day: string;
  end_day: string;
  imported_at: number;
  buckets_count: number;
}

export interface TrustedDevice {
  id: number;
  created_at: number;
  expires_at: number;
  last_used_at: number;
  user_agent: string;
  ip: string;
  current: boolean;
}

export interface PasskeyInfo {
  id: number;
  name: string;
  created_at: number;
  last_used_at?: number;
  backup_eligible: boolean;
  backup_state: boolean;
}

export interface PasskeyListResponse {
  enabled: boolean;
  passkeys: PasskeyInfo[];
  max_passkeys: number;
}

export class ApiError extends Error {
  status: number;
  code: string;
  type: string;
  retryAfterMs?: number;

  constructor(message: string, status: number, code = "", type = "", retryAfterMs?: number) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.type = type;
    this.retryAfterMs = retryAfterMs;
  }
}

interface RequestOptions {
  method?: string;
  body?: unknown;
  rawBody?: BodyInit;
  headers?: Record<string, string>;
  authEvent?: boolean;
}

const PUBLIC_AUTH_PATHS = new Set([
  "/api/auth/state",
  "/api/auth/login",
  "/api/auth/totp/setup",
  "/api/auth/totp/setup/confirm",
  "/api/auth/totp/verify",
  "/api/auth/recovery/verify",
]);

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { method = "GET", body, rawBody, authEvent = true } = options;
  const headers: Record<string, string> = { Accept: "application/json", ...(options.headers ?? {}) };
  const init: RequestInit = { method, credentials: "same-origin", headers };
  if (rawBody !== undefined) {
    init.body = rawBody;
  } else if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  let response: Response;
  try {
    response = await fetch(path, init);
  } catch {
    throw new ApiError("无法连接网关，请检查网络后重试", 0, "network_error");
  }
  if (response.status === 204) {
    return undefined as T;
  }
  const text = await response.text();
  let payload: unknown = null;
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = null;
    }
  }
  if (!response.ok) {
    let message = `请求失败（HTTP ${response.status}）`;
    let code = "";
    let type = "";
    if (payload && typeof payload === "object" && "error" in payload) {
      const error = (payload as { error?: { message?: string; code?: string; type?: string } }).error;
      if (error?.message) message = error.message;
      if (error?.code) code = error.code;
      if (error?.type) type = error.type;
    }
    let retryAfterMs: number | undefined;
    const retryHeader = response.headers.get("Retry-After");
    if (retryHeader) {
      const seconds = Number(retryHeader);
      if (Number.isFinite(seconds)) retryAfterMs = seconds * 1000;
    }
    if (
      response.status === 401 &&
      authEvent &&
      !PUBLIC_AUTH_PATHS.has(path.split("?")[0]) &&
      !path.startsWith("/api/auth/totp/rebind/")
    ) {
      window.dispatchEvent(new Event("gateway:auth-changed"));
    }
    throw new ApiError(message, response.status, code, type, retryAfterMs);
  }
  if (payload === null && text) {
    throw new ApiError("网关返回了无法解析的响应", response.status, "invalid_response");
  }
  return payload as T;
}

export const api = {
  get<T>(path: string, authEvent = true): Promise<T> {
    return request<T>(path, { authEvent });
  },
  post<T>(path: string, body?: unknown, authEvent = true): Promise<T> {
    return request<T>(path, { method: "POST", body, authEvent });
  },
  patch<T>(path: string, body?: unknown, authEvent = true): Promise<T> {
    return request<T>(path, { method: "PATCH", body, authEvent });
  },
  put<T>(path: string, body?: unknown, authEvent = true): Promise<T> {
    return request<T>(path, { method: "PUT", body, authEvent });
  },
  delete<T>(path: string, authEvent = true): Promise<T> {
    return request<T>(path, { method: "DELETE", authEvent });
  },
  uploadZip<T>(path: string, file: Blob): Promise<T> {
    return request<T>(path, {
      method: "POST",
      rawBody: file,
      headers: { "Content-Type": "application/zip" },
      authEvent: true,
    });
  },
};

export function queryString(params: Record<string, string | number | undefined | null>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === "") continue;
    search.set(key, String(value));
  }
  const encoded = search.toString();
  return encoded ? `?${encoded}` : "";
}
