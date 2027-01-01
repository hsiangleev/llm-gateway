import { useEffect, useRef, useState, type FormEvent } from "react";
import { ChevronLeft, ChevronRight, Clock, RefreshCw, Search, ScrollText, SlidersHorizontal } from "lucide-react";
import { api, queryString, type ApiKeyInfo, type LogListResponse, type RequestLog } from "../api";
import { useCurrency } from "../currency";
import { Modal } from "../components/Modal";
import { CopyButton, EmptyState, LoadingBlock, PageHeader, Spinner } from "../components/ui";
import {
  asTimestamp,
  capabilityLabel,
  endpointLabel,
  endpointOptions,
  errorMessage,
  formatBytes,
  formatDateTime,
  formatDuration,
  formatNumber,
  statusLabel,
} from "../utils";

interface LogFilters {
  keyId: string;
  endpoint: string;
  status: string;
  model: string;
  requestId: string;
  from: string;
  to: string;
}

const emptyFilters: LogFilters = { keyId: "", endpoint: "", status: "", model: "", requestId: "", from: "", to: "" };
const PAGE_SIZE = 20;

export function LogsPage() {
  const { formatCost } = useCurrency();
  const [draft, setDraft] = useState<LogFilters>(emptyFilters);
  const [applied, setApplied] = useState<LogFilters>(emptyFilters);
  const [keys, setKeys] = useState<ApiKeyInfo[]>([]);
  const [logs, setLogs] = useState<RequestLog[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageCount, setPageCount] = useState(1);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [detailId, setDetailId] = useState<number | null>(null);
  const [detail, setDetail] = useState<RequestLog | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState("");
  const [filtersOpen, setFiltersOpen] = useState(true);
  const sequence = useRef(0);
  const hasFilters = Object.values(applied).some((value) => value.trim() !== "");

  const loadLogs = async (targetPage: number, filters: LogFilters) => {
    const requestId = ++sequence.current;
    setLoading(true);
    setError("");
    try {
      const path = "/api/logs" + queryString({
        page: targetPage,
        page_size: PAGE_SIZE,
        key_id: filters.keyId || undefined,
        endpoint: filters.endpoint || undefined,
        status: filters.status || undefined,
        model: filters.model.trim() || undefined,
        request_id: filters.requestId.trim() || undefined,
        from: asTimestamp(filters.from),
        to: asTimestamp(filters.to),
      });
      const data = await api.get<LogListResponse>(path);
      if (requestId !== sequence.current) return;
      setLogs(data.items ?? []);
      setTotal(data.total ?? 0);
      setPage(data.page ?? targetPage);
      setPageCount(data.page_count ?? 1);
    } catch (err) {
      if (requestId === sequence.current) setError(errorMessage(err));
    } finally {
      if (requestId === sequence.current) setLoading(false);
    }
  };

  useEffect(() => {
    void loadLogs(page, applied);
  }, [page, applied]);

  useEffect(() => {
    api
      .get<{ items: ApiKeyInfo[] }>("/api/keys")
      .then((data) => setKeys(data.items ?? []))
      .catch(() => setKeys([]));
  }, []);

  const applyFilters = (event: FormEvent) => {
    event.preventDefault();
    if (page === 1) {
      setApplied({ ...draft });
    } else {
      setPage(1);
      setApplied({ ...draft });
    }
  };

  const resetFilters = () => {
    setDraft(emptyFilters);
    setApplied(emptyFilters);
    setPage(1);
  };

  const openDetail = async (id: number) => {
    setDetailId(id);
    setDetail(null);
    setDetailError("");
    setDetailLoading(true);
    try {
      const data = await api.get<{ log: RequestLog }>(`/api/logs/${id}`);
      setDetail(data.log);
    } catch (err) {
      setDetailError(errorMessage(err));
    } finally {
      setDetailLoading(false);
    }
  };

  return (
    <div className="page">
      <PageHeader
        title="请求记录"
        description="仅记录请求元数据、Token 用量与上游尝试，不保存提示词、回复正文、上传文件或生成图片。"
        actions={
          <button type="button" className="btn btn-secondary" onClick={() => void loadLogs(page, applied)} disabled={loading}>
            {loading ? <Spinner size={16} /> : <RefreshCw size={16} />}
            刷新
          </button>
        }
      />

      <form className="panel filter-panel" onSubmit={applyFilters}>
        <div className="filter-bar">
          <button type="button" className="btn btn-ghost btn-sm" onClick={() => setFiltersOpen((value) => !value)}>
            <SlidersHorizontal size={15} /> 筛选条件
          </button>
          <span className="filter-summary">按 Key、模型、接口、状态与时间定位请求</span>
        </div>
        {filtersOpen && (
          <>
            <div className="filter-grid">
              <label className="filter-field">
                <span>模型搜索</span>
                <input
                  className="text-input"
                  value={draft.model}
                  onChange={(event) => setDraft({ ...draft, model: event.target.value })}
                  placeholder="例如 deepseek"
                />
              </label>
              <label className="filter-field">
                <span>API Key</span>
                <select className="text-input select-input" value={draft.keyId} onChange={(event) => setDraft({ ...draft, keyId: event.target.value })}>
                  <option value="">全部 Key</option>
                  {keys.map((key) => (
                    <option key={key.id} value={key.id}>{key.name}</option>
                  ))}
                </select>
              </label>
              <label className="filter-field">
                <span>请求 ID</span>
                <input
                  className="text-input mono"
                  value={draft.requestId}
                  onChange={(event) => setDraft({ ...draft, requestId: event.target.value })}
                  placeholder="req_..."
                  spellCheck={false}
                />
              </label>
              <label className="filter-field">
                <span>接口</span>
                <select className="text-input select-input" value={draft.endpoint} onChange={(event) => setDraft({ ...draft, endpoint: event.target.value })}>
                  {endpointOptions.map((item) => (
                    <option key={item.value} value={item.value}>{item.label}</option>
                  ))}
                </select>
              </label>
              <label className="filter-field">
                <span>状态</span>
                <select className="text-input select-input" value={draft.status} onChange={(event) => setDraft({ ...draft, status: event.target.value })}>
                  <option value="">全部状态</option>
                  <option value="success">成功</option>
                  <option value="error">失败</option>
                  <option value="canceled">已取消</option>
                  <option value="pending">进行中</option>
                </select>
              </label>
              <label className="filter-field">
                <span>开始时间</span>
                <input className="text-input" type="datetime-local" value={draft.from} onChange={(event) => setDraft({ ...draft, from: event.target.value })} />
              </label>
              <label className="filter-field">
                <span>结束时间</span>
                <input className="text-input" type="datetime-local" value={draft.to} onChange={(event) => setDraft({ ...draft, to: event.target.value })} />
              </label>
            </div>
            <div className="filter-actions">
              <button type="button" className="btn btn-ghost" onClick={resetFilters}>重置</button>
              <button type="submit" className="btn btn-primary" disabled={loading}>
                {loading ? <Spinner size={16} /> : <Search size={16} />}
                查询
              </button>
            </div>
          </>
        )}
      </form>

      {error && (
        <div className="notice notice-danger inline-error">
          <span>{error}</span>
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => void loadLogs(page, applied)}>
            重试
          </button>
        </div>
      )}

      <div className="panel">
        <div className="panel-head">
          <div>
            <div className="panel-title">请求流水</div>
            <div className="panel-subtitle">点击一行查看各上游尝试详情；失败的切换尝试也会保留在此次请求下。</div>
          </div>
          <span className="count-chip">共 {formatNumber(total)} 条</span>
        </div>
        {loading && logs.length === 0 ? (
          <LoadingBlock />
        ) : logs.length === 0 ? (
          <EmptyState
            icon={<ScrollText size={24} />}
            title={hasFilters ? "没有符合条件的记录" : "还没有请求记录"}
            description={hasFilters ? "试试放宽筛选条件，或重置后重新查询。" : "客户端使用 API Key 调用网关后，这里会出现每次请求的元数据。"}
            action={
              hasFilters ? (
                <button type="button" className="btn btn-secondary" onClick={resetFilters}>重置筛选</button>
              ) : undefined
            }
          />
        ) : (
          <>
            <div className={`table-wrap${loading ? " table-loading" : ""}`}>
              <table className="data-table logs-table">
                <thead>
                  <tr>
                    <th>时间</th>
                    <th>接口</th>
                    <th>API Key</th>
                    <th>模型</th>
                    <th>上游</th>
                    <th>状态</th>
                    <th className="num">用量</th>
                    <th className="num">费用</th>
                    <th className="num">首 Token</th>
                    <th className="num">耗时</th>
                  </tr>
                </thead>
                <tbody>
                  {logs.map((log) => (
                    <tr key={log.id} className="clickable-row" onClick={() => void openDetail(log.id)}>
                      <td>
                        <div className="time-cell">
                          <Clock size={14} />
                          <span>{formatDateTime(log.created_at)}</span>
                        </div>
                      </td>
                      <td>
                        <span className={`endpoint-tag endpoint-${log.endpoint.replace(".", "-")}`}>{endpointLabel(log.endpoint)}</span>
                      </td>
                      <td>{log.key_name || "—"}</td>
                      <td>
                        <div className="cell-main mono">{log.external_model || "—"}</div>
                      </td>
                      <td>
                        <div className="cell-main">{log.selected_channel_name || "—"}</div>
                        {log.selected_upstream_model && <div className="cell-sub mono">{log.selected_upstream_model}</div>}
                      </td>
                      <td>
                        <StatusBadge status={log.status} statusCode={log.status_code} />
                      </td>
                      <td className="num">
                        <UsageSummary log={log} />
                      </td>
                      <td className="num" title={log.estimated_cost_usd > 0 ? formatCost(log.estimated_cost_usd, true) : "参考价估算 · 非账单"}>
                        {formatCost(log.estimated_cost_usd)}
                      </td>
                      <td className="num" title={log.is_stream ? undefined : "非流式请求"}>
                        {log.is_stream && log.first_token_ms !== undefined ? formatDuration(log.first_token_ms) : "—"}
                      </td>
                      <td className="num">{formatDuration(log.latency_ms)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="pagination">
              <span>第 {page} / {pageCount} 页 · 共 {formatNumber(total)} 条</span>
              <div className="pagination-actions">
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => setPage((value) => Math.max(1, value - 1))} disabled={page <= 1 || loading}>
                  <ChevronLeft size={15} /> 上一页
                </button>
                <button type="button" className="btn btn-secondary btn-sm" onClick={() => setPage((value) => Math.min(pageCount, value + 1))} disabled={page >= pageCount || loading}>
                  下一页 <ChevronRight size={15} />
                </button>
              </div>
            </div>
          </>
        )}
      </div>

      {detailId !== null && (
        <Modal title="请求详情" size="xl" onClose={() => setDetailId(null)}>
          {detailLoading && <LoadingBlock label="正在读取请求元数据…" />}
          {detailError && <div className="notice notice-danger">{detailError}</div>}
          {detail && <RequestDetail log={detail} />}
        </Modal>
      )}
    </div>
  );
}

function UsageSummary({ log }: { log: RequestLog }) {
  if (log.endpoint.startsWith("images")) {
    if (log.image_count !== undefined) return <span>{formatNumber(log.image_count)} 张</span>;
  }
  if (log.total_tokens !== undefined) return <span>{formatNumber(log.total_tokens)} tokens</span>;
  if (log.image_count !== undefined) return <span>{formatNumber(log.image_count)} 张</span>;
  return <span className="muted">—</span>;
}

function StatusBadge({ status, statusCode }: { status: string; statusCode?: number }) {
  return (
    <span className={`status-badge status-${status}`} title={statusCode ? `HTTP ${statusCode}` : undefined}>
      <i />
      {statusLabel(status)}
      {statusCode ? <span className="status-code">· {statusCode}</span> : null}
    </span>
  );
}

function OutcomeBadge({ outcome }: { outcome: string }) {
  const label = outcome === "success" ? "成功" : outcome === "timeout" ? "超时" : outcome === "canceled" ? "取消" : "失败";
  return <span className={`status-badge status-${outcome === "success" ? "success" : outcome === "canceled" ? "canceled" : "error"}`}><i />{label}</span>;
}

function RequestDetail({ log }: { log: RequestLog }) {
  const { formatCost } = useCurrency();
  const usageItems = [
    { label: "输入 Token", value: log.prompt_tokens },
    { label: "输出 Token", value: log.completion_tokens },
    { label: "总 Token", value: log.total_tokens },
    { label: "缓存读取 Token", value: log.cached_tokens },
    { label: "缓存写入 Token", value: log.cache_write_tokens },
    { label: "图片数量", value: log.image_count },
  ];
  return (
    <div className="detail">
      <div className={`detail-banner detail-banner-${log.status}`}>
        <StatusBadge status={log.status} statusCode={log.status_code} />
        <div>
          <strong>{log.external_model || endpointLabel(log.endpoint)}</strong>
          <span>{log.error_message || (log.status === "success" ? "上游已正常返回" : statusLabel(log.status))}</span>
        </div>
        <div className="detail-banner-time">{formatDateTime(log.created_at)}</div>
      </div>

      {(log.error_code || log.error_message) && (
        <div className="notice notice-danger">
          {log.error_code && <code>{log.error_code}</code>} {log.error_message}
        </div>
      )}

      <div className="detail-grid">
        <DetailItem label="请求 ID" value={log.request_id} mono copy />
        <DetailItem label="API Key" value={log.key_name || "—"} />
        <DetailItem label="接口" value={endpointLabel(log.endpoint)} />
        <DetailItem label="接口能力" value={capabilityLabel(log.capability) || "—"} />
        <DetailItem label="上游" value={log.selected_channel_name || "未选择"} />
        <DetailItem label="上游模型" value={log.selected_upstream_model || "—"} mono />
        <DetailItem label="流式" value={log.is_stream ? "是" : "否"} />
        <DetailItem label="耗时" value={formatDuration(log.latency_ms)} />
        <DetailItem
          label="首 Token"
          value={log.is_stream ? formatDuration(log.first_token_ms) : "—（非流式）"}
        />
        <DetailItem label="估算费用" value={`${formatCost(log.estimated_cost_usd, true)}（参考价估算 · 非账单）`} />
        <DetailItem label="客户端 IP" value={log.client_ip || "—"} mono />
        <DetailItem label="请求 / 响应字节" value={`${formatBytes(log.request_bytes)} / ${formatBytes(log.response_bytes)}`} />
        <DetailItem label="完成时间" value={formatDateTime(log.completed_at)} />
        <DetailItem label="日期（网关时区）" value={log.usage_day || "—"} />
      </div>

      <div className="detail-section">
        <div className="detail-section-title">元数据用量</div>
        <div className="usage-grid">
          {usageItems.map((item) => (
            <div key={item.label} className="usage-card">
              <span>{item.label}</span>
              <strong>{item.value === undefined ? "—" : formatNumber(item.value)}</strong>
            </div>
          ))}
        </div>
      </div>

      <div className="detail-section">
        <div className="detail-section-title">上游尝试 <span>{log.attempts?.length ?? 0}</span></div>
        {(log.attempts?.length ?? 0) === 0 ? (
          <div className="detail-empty">没有尝试上游（可能是模型不存在或请求格式错误）。</div>
        ) : (
          <div className="table-wrap">
            <table className="data-table compact attempts-table">
              <thead>
                <tr>
                  <th>#</th>
                  <th>上游</th>
                  <th>上游模型</th>
                  <th className="num">优先级</th>
                  <th>结果</th>
                  <th className="num">状态码</th>
                  <th className="num">耗时</th>
                  <th>错误</th>
                </tr>
              </thead>
              <tbody>
                {log.attempts?.map((attempt) => (
                  <tr key={attempt.id}>
                    <td>{attempt.attempt_no}</td>
                    <td>{attempt.channel_name}</td>
                    <td><code className="inline-code">{attempt.upstream_model}</code></td>
                    <td className="num">{attempt.priority}</td>
                    <td><OutcomeBadge outcome={attempt.outcome} /></td>
                    <td className="num">{attempt.status_code || "—"}</td>
                    <td className="num">{formatDuration(attempt.latency_ms)}</td>
                    <td className="attempt-error">{attempt.error_code ? <code>{attempt.error_code}</code> : <span className="muted">—</span>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="detail-foot">
        <span>仅保存元数据。提示词、回复内容、上传文件与图片本身均不会被记录。</span>
        <CopyButton text={log.request_id} label="复制请求 ID" className="btn btn-secondary btn-sm" />
      </div>
    </div>
  );
}

function DetailItem({ label, value, mono = false, copy = false }: { label: string; value: string; mono?: boolean; copy?: boolean }) {
  return (
    <div className="detail-item">
      <span>{label}</span>
      <div className={`detail-value${mono ? " mono" : ""}`}>
        <span>{value}</span>
        {copy && <CopyButton text={value} iconOnly className="icon-btn small" />}
      </div>
    </div>
  );
}
