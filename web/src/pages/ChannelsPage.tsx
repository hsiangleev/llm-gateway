import { useEffect, useState, type FormEvent } from "react";
import { Eye, EyeOff, Loader2, Pencil, Plus, Server, Trash2 } from "lucide-react";
import { api, type ChannelInfo } from "../api";
import { ConfirmDialog, Modal } from "../components/Modal";
import { EmptyState, LoadingBlock, PageHeader, Toggle } from "../components/ui";
import { errorMessage } from "../utils";
import { useToast } from "../toast";

interface ChannelForm {
  name: string;
  baseURL: string;
  apiKey: string;
  enabled: boolean;
  injectStreamUsage: boolean;
  pricingProvider: string;
}

const emptyForm: ChannelForm = {
  name: "",
  baseURL: "",
  apiKey: "",
  enabled: true,
  injectStreamUsage: true,
  pricingProvider: "",
};

export function ChannelsPage() {
  const toast = useToast();
  const [channels, setChannels] = useState<ChannelInfo[]>([]);
  const [providers, setProviders] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [formMode, setFormMode] = useState<"create" | "edit" | null>(null);
  const [editing, setEditing] = useState<ChannelInfo | null>(null);
  const [form, setForm] = useState<ChannelForm>(emptyForm);
  const [showKey, setShowKey] = useState(false);
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);
  const [togglingId, setTogglingId] = useState<number | null>(null);
  const [deleting, setDeleting] = useState<ChannelInfo | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);

  const load = async () => {
    setLoading(true);
    setLoadError("");
    try {
      const [data, providerData] = await Promise.all([
        api.get<{ items: ChannelInfo[] }>("/api/channels"),
        api.get<{ items: string[] }>("/api/pricing/providers").catch(() => ({ items: [] })),
      ]);
      setChannels(data.items ?? []);
      setProviders(providerData.items ?? []);
    } catch (err) {
      setLoadError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const openCreate = () => {
    setEditing(null);
    setForm(emptyForm);
    setFormError("");
    setShowKey(false);
    setFormMode("create");
  };

  const openEdit = (channel: ChannelInfo) => {
    setEditing(channel);
    setForm({
      name: channel.name,
      baseURL: channel.base_url,
      apiKey: "",
      enabled: channel.enabled,
      injectStreamUsage: channel.inject_stream_usage,
      pricingProvider: channel.pricing_provider ?? "",
    });
    setFormError("");
    setShowKey(false);
    setFormMode("edit");
  };

  const closeForm = () => {
    if (saving) return;
    setFormMode(null);
    setEditing(null);
    setFormError("");
  };

  const submitForm = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    if (!form.name.trim()) {
      setFormError("请输入上游名称");
      return;
    }
    if (!form.baseURL.trim()) {
      setFormError("请输入 Base URL");
      return;
    }
    setSaving(true);
    setFormError("");
    try {
      if (formMode === "create") {
        const result = await api.post<{ channel: ChannelInfo }>("/api/channels", {
          name: form.name.trim(),
          base_url: form.baseURL.trim(),
          api_key: form.apiKey.trim(),
          enabled: form.enabled,
          inject_stream_usage: form.injectStreamUsage,
          pricing_provider: form.pricingProvider,
        });
        setChannels((current) => [result.channel, ...current]);
        toast.success("上游已创建");
      } else if (editing) {
        const payload: Record<string, unknown> = {
          name: form.name.trim(),
          base_url: form.baseURL.trim(),
          enabled: form.enabled,
          inject_stream_usage: form.injectStreamUsage,
          pricing_provider: form.pricingProvider,
        };
        if (form.apiKey.trim()) payload.api_key = form.apiKey.trim();
        const result = await api.patch<{ channel: ChannelInfo }>(`/api/channels/${editing.id}`, payload);
        setChannels((current) => current.map((item) => (item.id === editing.id ? result.channel : item)));
        toast.success("上游已保存");
      }
      setFormMode(null);
      setEditing(null);
    } catch (err) {
      setFormError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const toggleEnabled = async (channel: ChannelInfo, next: boolean) => {
    setTogglingId(channel.id);
    try {
      const result = await api.patch<{ channel: ChannelInfo }>(`/api/channels/${channel.id}`, { enabled: next });
      setChannels((current) => current.map((item) => (item.id === channel.id ? result.channel : item)));
      toast.success(next ? "上游已启用" : "上游已停用");
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setTogglingId(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleting || deleteBusy) return;
    setDeleteBusy(true);
    try {
      await api.delete(`/api/channels/${deleting.id}`);
      setChannels((current) => current.filter((item) => item.id !== deleting.id));
      toast.success("上游已删除");
      setDeleting(null);
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setDeleteBusy(false);
    }
  };

  return (
    <div className="page">
      <PageHeader
        title="上游"
        description="所有上游都按 OpenAI 兼容协议转发。Base URL 只填写 API 根地址，系统会自动追加 /chat/completions、/images/generations 等路径。"
        actions={
          <button type="button" className="btn btn-primary" onClick={openCreate}>
            <Plus size={17} /> 添加上游
          </button>
        }
      />

      {loadError && (
        <div className="notice notice-danger inline-error">
          <span>{loadError}</span>
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => void load()}>
            重试
          </button>
        </div>
      )}

      <div className="panel">
        <div className="panel-head">
          <div>
            <div className="panel-title">已配置的上游</div>
            <div className="panel-subtitle">DeepSeek 可填写 https://api.deepseek.com；OpenAI 兼容服务填写到其 /v1 根路径。</div>
          </div>
          <span className="count-chip">{channels.length} 个</span>
        </div>
        {loading ? (
          <LoadingBlock />
        ) : channels.length === 0 ? (
          <EmptyState
            icon={<Server size={24} />}
            title="还没有上游"
            description="先添加一个 OpenAI 兼容服务，再把模型路由指向它。"
            action={
              <button type="button" className="btn btn-primary" onClick={openCreate}>
                <Plus size={16} /> 添加上游
              </button>
            }
          />
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>上游</th>
                  <th>Base URL</th>
                  <th>密钥</th>
                  <th>启用</th>
                  <th>用量注入</th>
                  <th>价格 Provider</th>
                  <th className="num">路由</th>
                  <th className="actions-col">操作</th>
                </tr>
              </thead>
              <tbody>
                {channels.map((channel) => (
                  <tr key={channel.id}>
                    <td>
                      <div className="channel-cell">
                        <span className="channel-avatar">{channel.name.slice(0, 1).toUpperCase()}</span>
                        <strong>{channel.name}</strong>
                      </div>
                    </td>
                    <td>
                      <code className="url-code" title={channel.base_url}>{channel.base_url}</code>
                    </td>
                    <td>
                      {channel.has_api_key ? (
                        <span className="key-hint">已配置 <code>••••{channel.api_key_hint}</code></span>
                      ) : (
                        <span className="muted">未设置</span>
                      )}
                    </td>
                    <td>
                      <div className="toggle-cell">
                        <Toggle
                          checked={channel.enabled}
                          label={`${channel.enabled ? "停用" : "启用"}上游 ${channel.name}`}
                          disabled={togglingId === channel.id}
                          onChange={(next) => void toggleEnabled(channel, next)}
                        />
                        <span className={channel.enabled ? "status-text enabled" : "status-text"}>{channel.enabled ? "启用" : "停用"}</span>
                      </div>
                    </td>
                    <td>
                      <span className="mini-tag">{channel.inject_stream_usage ? "自动请求用量" : "保持原样"}</span>
                    </td>
                    <td>
                      <span className={channel.pricing_provider ? "mini-tag" : "mini-tag muted"}>{channel.pricing_provider || "自动"}</span>
                    </td>
                    <td className="num">
                      <span className={channel.route_count ? "count-chip" : "count-chip muted"}>{channel.route_count}</span>
                    </td>
                    <td className="actions-cell">
                      <button type="button" className="btn btn-ghost btn-sm" onClick={() => openEdit(channel)}>
                        <Pencil size={15} /> 编辑
                      </button>
                      <button
                        type="button"
                        className="btn btn-ghost btn-sm danger-text"
                        onClick={() => setDeleting(channel)}
                        disabled={channel.route_count > 0}
                        title={channel.route_count > 0 ? "请先删除使用该上游的模型路由" : "删除上游"}
                      >
                        <Trash2 size={15} /> 删除
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {formMode && (
        <Modal
          title={formMode === "create" ? "添加上游" : "编辑上游"}
          onClose={closeForm}
          size="lg"
          closeOnBackdrop={!saving}
          footer={
            <>
              <button type="button" className="btn btn-secondary" onClick={closeForm} disabled={saving}>
                取消
              </button>
              <button type="submit" form="channel-form" className="btn btn-primary" disabled={saving}>
                {saving && <Loader2 size={16} className="spin" />}
                {formMode === "create" ? "创建上游" : "保存"}
              </button>
            </>
          }
        >
          <form id="channel-form" className="form-stack" onSubmit={submitForm}>
            <div className="form-grid two">
              <label className="field">
                <span>名称</span>
                <input
                  className="text-input"
                  value={form.name}
                  onChange={(event) => setForm({ ...form, name: event.target.value })}
                  placeholder="例如：DeepSeek 主账号"
                  maxLength={80}
                  autoFocus
                />
              </label>
              <label className="field">
                <span>Base URL</span>
                <input
                  className="text-input"
                  value={form.baseURL}
                  onChange={(event) => setForm({ ...form, baseURL: event.target.value })}
                  placeholder="https://api.deepseek.com"
                  spellCheck={false}
                />
              </label>
            </div>
            <div className="field-help">
              系统会在这个地址后追加接口路径。不要在这里填写 /chat/completions 或 /images/generations。
            </div>
            <label className="field">
              <span>价格 Provider（可选）</span>
              <select
                className="text-input select-input"
                value={form.pricingProvider}
                onChange={(event) => setForm({ ...form, pricingProvider: event.target.value })}
              >
                <option value="">自动匹配（按名称和 Base URL）</option>
                {providers.map((provider) => (
                  <option key={provider} value={provider}>{provider}</option>
                ))}
              </select>
              <small>用于费用估算的 models.dev 价格来源。留空则按上游名称和 Base URL 自动匹配；手动选择后优先使用该 Provider 的价格。</small>
            </label>
            <label className="field">
              <span>上游 API Key</span>
              <div className="input-with-action">
                <input
                  className="text-input mono"
                  type={showKey ? "text" : "password"}
                  value={form.apiKey}
                  onChange={(event) => setForm({ ...form, apiKey: event.target.value })}
                  placeholder={formMode === "edit" && editing?.has_api_key ? `已保存，末尾 ${editing.api_key_hint}；留空保持不变` : "sk-..."}
                  autoComplete="new-password"
                  spellCheck={false}
                />
                <button
                  type="button"
                  className="input-action"
                  aria-label={showKey ? "隐藏输入的上游密钥" : "显示输入的上游密钥"}
                  title={showKey ? "隐藏" : "显示"}
                  onClick={() => setShowKey((value) => !value)}
                >
                  {showKey ? <EyeOff size={16} /> : <Eye size={16} />}
                </button>
              </div>
              <small>保存后后台不会回显上游 Key 的完整值；编辑时留空表示保持不变。</small>
            </label>
            <div className="form-switches">
              <div className="checkbox-row">
                <Toggle checked={form.enabled} label="启用上游" onChange={(next) => setForm({ ...form, enabled: next })} />
                <div>
                  <strong>启用这个上游</strong>
                  <small>停用后不再参与模型路由选择。</small>
                </div>
              </div>
              <div className="checkbox-row">
                <Toggle
                  checked={form.injectStreamUsage}
                  label="流式请求自动请求用量"
                  onChange={(next) => setForm({ ...form, injectStreamUsage: next })}
                />
                <div>
                  <strong>流式请求自动请求 usage</strong>
                  <small>在开启流式时加入 stream_options.include_usage。若上游兼容服务不支持，请关闭此项。</small>
                </div>
              </div>
            </div>
            {formError && <div className="form-error">{formError}</div>}
          </form>
        </Modal>
      )}

      {deleting && (
        <ConfirmDialog
          title="删除上游"
          message={
            <>
              确定删除上游 <strong>{deleting.name}</strong> 吗？该操作不可恢复。若仍有关联的模型路由，系统会拒绝删除。
            </>
          }
          confirmLabel="删除"
          danger
          busy={deleteBusy}
          onConfirm={() => void confirmDelete()}
          onClose={() => setDeleting(null)}
        />
      )}
    </div>
  );
}
