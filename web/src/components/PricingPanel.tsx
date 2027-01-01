import { useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2, Clock, Coins, RefreshCw } from "lucide-react";
import { api, type PricingStatus } from "../api";
import { Spinner } from "./ui";
import { errorMessage, formatDateTime, formatNumber } from "../utils";
import { useCurrency } from "../currency";
import { useToast } from "../toast";

export function PricingPanel({ onSynced }: { onSynced?: () => void }) {
  const toast = useToast();
  const { applyPricingStatus } = useCurrency();
  const [status, setStatus] = useState<PricingStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [syncing, setSyncing] = useState(false);

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const data = await api.get<PricingStatus>("/api/pricing");
      setStatus(data);
      applyPricingStatus(data);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const sync = async () => {
    if (syncing) return;
    setSyncing(true);
    setError("");
    try {
      const data = await api.post<PricingStatus>("/api/pricing/sync");
      setStatus(data);
      applyPricingStatus(data);
      onSynced?.();
      toast.success("模型参考价已同步");
    } catch (err) {
      toast.error(errorMessage(err));
      await load();
    } finally {
      setSyncing(false);
    }
  };

  const hasSync = Boolean(status?.synced_at);
  const failed = status?.status === "error";

  return (
    <section className="panel pricing-panel">
      <div className="panel-head">
        <div className="panel-title-wrap">
          <span className="panel-icon"><Coins size={18} /></span>
          <div>
            <div className="panel-title">模型价格（费用估算）</div>
            <div className="panel-subtitle">自动从 models.dev 同步参考价，用于总览的费用估算，无需手动维护价格表</div>
          </div>
        </div>
        <div className="pricing-actions">
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => void load()} disabled={loading || syncing}>
            {loading ? <Spinner size={15} /> : <RefreshCw size={15} />}
            刷新
          </button>
          <button type="button" className="btn btn-primary btn-sm" onClick={() => void sync()} disabled={loading || syncing}>
            {syncing ? <Spinner size={15} /> : <RefreshCw size={15} />}
            {syncing ? "正在同步…" : "立即同步"}
          </button>
        </div>
      </div>
      <div className="pricing-hint">
        参考价为 models.dev 提供的美元 / 百万 Token 基础费率，界面默认按人民币换算显示，可在右上角切换美元。同名模型优先按上游通道名称匹配 provider，匹配不到时按固定优先级取价。
        费用按「未缓存输入 × 输入价 + 缓存读取 × 缓存读价 + 缓存写入 × 缓存写价 + 输出 × 输出价」估算，不处理上下文分档或图片单价；如配置了分时规则（包括法定节假日、指定日期/节假日规则），会在基础估算上按请求时间乘以对应倍率，
        也不代表实际账单。匹配不到参考价的模型按 0 计，不会猜测价格。
      </div>
      {error && (
        <div className="notice notice-danger inline-error">
          <span>{error}</span>
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => void load()}>重试</button>
        </div>
      )}
      {loading && !status ? (
        <div className="loading-block"><Spinner /><span>正在读取价格状态…</span></div>
      ) : status ? (
        <>
          <div className="pricing-status">
            <div className="pricing-stat">
              <span>数据来源</span>
              <strong>{status.source || "models.dev"}</strong>
            </div>
            <div className="pricing-stat">
              <span>上次同步</span>
              <strong><Clock size={13} /> {hasSync ? formatDateTime(status.synced_at) : "尚未同步"}</strong>
            </div>
            <div className="pricing-stat">
              <span>已同步</span>
              <strong>{formatNumber(status.model_count)} 个模型 · {formatNumber(status.provider_count)} 个 provider</strong>
            </div>
            <div className="pricing-stat">
              <span>同步状态</span>
              <strong className={failed ? "pricing-failed" : hasSync ? "pricing-ok" : ""}>
                {failed ? <AlertTriangle size={13} /> : hasSync ? <CheckCircle2 size={13} /> : null}
                {failed ? "上次同步失败" : hasSync ? "正常" : "未同步"}
              </strong>
            </div>
          </div>
          <div className="pricing-fx-note">
            <span>人民币换算：</span>
            {status.usd_cny_rate > 0 ? (
              <strong>1 USD = ¥{status.usd_cny_rate.toFixed(4)}</strong>
            ) : (
              <strong className="pricing-failed">汇率尚未获取，暂以美元显示</strong>
            )}
            {status.fx_source && <span>{status.fx_source}</span>}
            {status.fx_synced_at > 0 && <span>更新于 {formatDateTime(status.fx_synced_at)}</span>}
            {status.fx_error && (
              <span className="pricing-failed">汇率更新失败：{status.fx_error}（保留上次汇率）</span>
            )}
          </div>
          {failed && status.error && (
            <div className="notice notice-danger inline-error">
              <span>上次同步失败：{status.error}{hasSync ? "（仍在使用上次成功的参考价）" : ""}</span>
            </div>
          )}
          {status.unpriced_models && status.unpriced_models.length > 0 && (
            <div className="pricing-unpriced">
              <span>未匹配到参考价、不参与费用估算的模型：</span>
              <div className="pricing-unpriced-list">
                {status.unpriced_models.map((model) => (
                  <code key={model}>{model}</code>
                ))}
              </div>
            </div>
          )}
        </>
      ) : null}
    </section>
  );
}
