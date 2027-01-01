import { useEffect, useRef, useState } from "react";
import { Clock, DatabaseBackup, RefreshCw, Trash2, Upload } from "lucide-react";
import { api, type UsageImportBatch } from "../api";
import { ConfirmDialog } from "./Modal";
import { EmptyState, Spinner } from "./ui";
import { errorMessage, formatDateTime, formatNumber, formatTokenCount } from "../utils";
import { useToast } from "../toast";

interface UsageImportListResponse {
  items: UsageImportBatch[];
}

export function UsageImportPanel() {
  const toast = useToast();
  const inputRef = useRef<HTMLInputElement | null>(null);
  const [items, setItems] = useState<UsageImportBatch[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [uploading, setUploading] = useState(false);
  const [deleting, setDeleting] = useState<UsageImportBatch | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const data = await api.get<UsageImportListResponse>("/api/usage-imports");
      setItems(data.items ?? []);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const upload = async (file: File) => {
    if (uploading) return;
    if (file.size > 32 * 1024 * 1024) {
      toast.error("压缩包不能超过 32 MB");
      return;
    }
    setUploading(true);
    try {
      await api.uploadZip<{ import: UsageImportBatch }>(
        `/api/usage-imports/usage-badge?filename=${encodeURIComponent(file.name)}`,
        file,
      );
      toast.success(`已导入 ${file.name}`);
      await load();
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setUploading(false);
    }
  };

  const confirmDelete = async () => {
    if (!deleting || deleteBusy) return;
    setDeleteBusy(true);
    try {
      await api.delete(`/api/usage-imports/${deleting.id}`);
      toast.success("已删除该导入批次");
      setDeleting(null);
      await load();
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setDeleteBusy(false);
    }
  };

  return (
    <section className="panel usage-import-panel">
      <div className="panel-head">
        <div className="panel-title-wrap">
          <span className="panel-icon"><DatabaseBackup size={18} /></span>
          <div>
            <div className="panel-title">历史用量导入</div>
            <div className="panel-subtitle">导入 usage-badge 导出的 .zip，只计入总览统计、用量趋势和年度活跃度</div>
          </div>
        </div>
        <div className="usage-import-actions">
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => void load()} disabled={loading}>
            {loading ? <Spinner size={15} /> : <RefreshCw size={15} />}
            刷新
          </button>
          <button
            type="button"
            className="btn btn-primary btn-sm"
            onClick={() => inputRef.current?.click()}
            disabled={uploading}
          >
            {uploading ? <Spinner size={15} /> : <Upload size={15} />}
            {uploading ? "正在导入…" : "选择压缩包"}
          </button>
          <input
            ref={inputRef}
            type="file"
            accept=".zip,application/zip"
            hidden
            onChange={(event) => {
              const file = event.target.files?.[0];
              event.target.value = "";
              if (file) void upload(file);
            }}
          />
        </div>
      </div>
      <div className="usage-import-hint">
        导入的记录按模型合并展示，不区分 provider，也不会写入请求记录；不会与网关已经记录的请求自动去重。源数据没有失败状态，导入的请求会按成功计入总数。重复上传同一个压缩包会被拒绝，如需重新导入请先删除原批次。
      </div>
      {error && (
        <div className="notice notice-danger inline-error">
          <span>{error}</span>
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => void load()}>重试</button>
        </div>
      )}
      {loading && items.length === 0 ? (
        <div className="loading-block"><Spinner /><span>正在读取导入记录…</span></div>
      ) : items.length === 0 ? (
        <EmptyState
          icon={<DatabaseBackup size={24} />}
          title="还没有导入历史用量"
          description="选择 usage-badge 导出的 .zip 文件，导入后会出现在总览的统计、趋势和年度活跃度中。"
        />
      ) : (
        <div className="usage-import-list">
          {items.map((item) => (
            <div key={item.id} className="usage-import-card">
              <div className="usage-import-icon"><DatabaseBackup size={19} /></div>
              <div className="usage-import-main">
                <div className="usage-import-title">
                  <strong>{item.filename || `批次 #${item.id}`}</strong>
                  <span className="current-chip">{item.format}</span>
                </div>
                <div className="usage-import-meta">
                  <span>{item.start_day} ~ {item.end_day}</span>
                  <span>设备 {item.device || "—"}{item.label ? ` · ${item.label}` : ""}</span>
                  <span>{formatNumber(item.rows_count)} 条会话-日记录 · {formatNumber(item.buckets_count)} 个小时桶</span>
                </div>
                <div className="usage-import-meta">
                  <span>{formatNumber(item.requests)} 次请求</span>
                  <span title={`${formatNumber(item.total_tokens)} tokens`}>{formatTokenCount(item.total_tokens)} tokens</span>
                  <span title={`缓存读取 ${formatNumber(item.cached_tokens)} tokens`}>缓存读取 {formatTokenCount(item.cached_tokens)}</span>
                  <span className="usage-import-time"><Clock size={13} /> 导入于 {formatDateTime(item.imported_at)}</span>
                </div>
              </div>
              <button
                type="button"
                className="btn btn-secondary btn-sm usage-import-delete"
                onClick={() => setDeleting(item)}
                disabled={deleteBusy}
              >
                <Trash2 size={15} /> 删除
              </button>
            </div>
          ))}
        </div>
      )}

      {deleting && (
        <ConfirmDialog
          title="删除历史用量导入"
          message={`将删除「${deleting.filename || `批次 #${deleting.id}`}」及其全部导入数据，这部分用量会从总览统计、趋势和年度活跃度中移除。网关自身的请求记录不受影响，此操作不可恢复。`}
          confirmLabel="删除导入"
          danger
          busy={deleteBusy}
          onConfirm={() => void confirmDelete()}
          onClose={() => {
            if (!deleteBusy) setDeleting(null);
          }}
        />
      )}
    </section>
  );
}
