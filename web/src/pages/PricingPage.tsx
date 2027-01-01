import { useEffect, useState } from "react";
import { ChevronLeft, ChevronRight, Coins, Search } from "lucide-react";
import { api, type PricingModelsResponse } from "../api";
import { PricingPanel } from "../components/PricingPanel";
import { TimePricingRules } from "../components/TimePricingRules";
import { EmptyState, LoadingBlock, PageHeader } from "../components/ui";
import { errorMessage, formatNumber } from "../utils";
import { useCurrency } from "../currency";

const PAGE_SIZE = 50;

export function PricingPage() {
  const { effectiveCurrency, usdCnyRate, fxSource } = useCurrency();
  const [query, setQuery] = useState("");
  const [page, setPage] = useState(1);
  const [data, setData] = useState<PricingModelsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError("");
    const timer = window.setTimeout(() => {
      const params = new URLSearchParams({
        q: query.trim(),
        page: String(page),
        page_size: String(PAGE_SIZE),
      });
      api
        .get<PricingModelsResponse>(`/api/pricing/models?${params.toString()}`)
        .then((result) => {
          if (active) setData(result);
        })
        .catch((err) => {
          if (active) setError(errorMessage(err));
        })
        .finally(() => {
          if (active) setLoading(false);
        });
    }, 250);
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [query, page, reloadKey]);

  const items = data?.items ?? [];
  const total = data?.total ?? 0;
  const pageCount = data?.page_count ?? 0;
  const unitLabel = effectiveCurrency === "CNY" ? "人民币" : "美元";
  const fxNote =
    effectiveCurrency === "CNY" && usdCnyRate > 0
      ? `1 USD = ¥${usdCnyRate.toFixed(4)}${fxSource ? `（${fxSource}）` : ""}`
      : "";

  return (
    <div className="page">
      <PageHeader
        title="模型价格"
        description="自动同步 models.dev 参考价，查看各模型的输入、缓存与输出单价；可配置分时价格规则，默认按人民币显示，可在右上角切换美元。"
      />

      <PricingPanel onSynced={() => setReloadKey((value) => value + 1)} />

      <TimePricingRules />

      <section className="panel pricing-models-panel">
        <div className="panel-head">
          <div className="panel-title-wrap">
            <span className="panel-icon"><Coins size={18} /></span>
            <div>
              <div className="panel-title">模型价目表</div>
              <div className="panel-subtitle">
                单位：{unitLabel} / 百万 Token{fxNote ? ` · ${fxNote}` : ""}
              </div>
            </div>
          </div>
          <div className="pricing-search">
            <Search size={15} />
            <input
              className="text-input"
              type="search"
              placeholder="搜索模型、provider 或显示名称"
              value={query}
              onChange={(event) => {
                setQuery(event.target.value);
                setPage(1);
              }}
            />
          </div>
        </div>

        {error && (
          <div className="notice notice-danger inline-error">
            <span>{error}</span>
            <button
              type="button"
              className="btn btn-secondary btn-sm"
              onClick={() => setReloadKey((value) => value + 1)}
            >
              重试
            </button>
          </div>
        )}

        {loading && items.length === 0 ? (
          <LoadingBlock label="正在读取模型价格…" />
        ) : items.length === 0 ? (
          <EmptyState
            icon={<Coins size={24} />}
            title={query.trim() ? "没有匹配的模型" : "还没有模型价格"}
            description={
              query.trim()
                ? "换个关键词试试，或清空搜索查看全部模型。"
                : "点击上方「立即同步」从 models.dev 获取参考价。"
            }
            action={
              query.trim() ? (
                <button type="button" className="btn btn-secondary" onClick={() => setQuery("")}>清空搜索</button>
              ) : undefined
            }
          />
        ) : (
          <>
            <div className={`table-wrap${loading ? " table-loading" : ""}`}>
              <table className="data-table compact pricing-table">
                <thead>
                  <tr>
                    <th>模型</th>
                    <th>Provider</th>
                    <th className="num">输入</th>
                    <th className="num">缓存读取</th>
                    <th className="num">缓存写入</th>
                    <th className="num">输出</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((item) => (
                    <tr key={`${item.provider}-${item.model}`}>
                      <td>
                        <div className="cell-main mono">{item.model}</div>
                        {item.display_name && item.display_name !== item.model && (
                          <div className="cell-sub">{item.display_name}</div>
                        )}
                      </td>
                      <td>
                        <span className="endpoint-tag">{item.provider}</span>
                      </td>
                      <td className="num">{formatPrice(item.input_per_million, effectiveCurrency, usdCnyRate)}</td>
                      <td className="num">{formatPrice(item.cache_read_per_million, effectiveCurrency, usdCnyRate)}</td>
                      <td className="num">{formatPrice(item.cache_write_per_million, effectiveCurrency, usdCnyRate)}</td>
                      <td className="num">{formatPrice(item.output_per_million, effectiveCurrency, usdCnyRate)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="pagination">
              <span>
                第 {data?.page ?? page} / {Math.max(1, pageCount)} 页 · 共 {formatNumber(total)} 个模型
              </span>
              <div className="pagination-actions">
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  onClick={() => setPage((value) => Math.max(1, value - 1))}
                  disabled={page <= 1 || loading}
                >
                  <ChevronLeft size={15} /> 上一页
                </button>
                <button
                  type="button"
                  className="btn btn-secondary btn-sm"
                  onClick={() => setPage((value) => Math.min(Math.max(1, pageCount), value + 1))}
                  disabled={page >= pageCount || loading}
                >
                  下一页 <ChevronRight size={15} />
                </button>
              </div>
            </div>
          </>
        )}
      </section>
    </div>
  );
}

function formatPrice(usdPerMillion: number, currency: "CNY" | "USD", rate: number): string {
  const symbol = currency === "CNY" ? "¥" : "$";
  const value = currency === "CNY" ? usdPerMillion * rate : usdPerMillion;
  if (!value || value <= 0) return `${symbol}0`;
  const digits = value < 0.01 ? 6 : 4;
  const text = value.toFixed(digits);
  return `${symbol}${text.includes(".") ? text.replace(/\.?0+$/, "") : text}`;
}
