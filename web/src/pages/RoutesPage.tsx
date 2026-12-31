import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Loader2, Pencil, Plus, Search, Trash2, Waypoints } from "lucide-react";
import { api, type Capability, type ChannelInfo, type RouteInfo } from "../api";
import { ConfirmDialog, Modal } from "../components/Modal";
import { ModelCombobox } from "../components/ModelCombobox";
import { EmptyState, LoadingBlock, PageHeader, Toggle } from "../components/ui";
import { capabilityLabel, errorMessage } from "../utils";
import { useToast } from "../toast";

interface RouteForm {
  alias: string;
  capability: Capability;
  upstreamModel: string;
  channelId: string;
  priority: string;
  enabled: boolean;
}

const emptyForm: RouteForm = {
  alias: "",
  capability: "chat",
  upstreamModel: "",
  channelId: "",
  priority: "100",
  enabled: true,
};

const capabilities: Array<{ value: Capability; label: string; hint: string }> = [
  { value: "chat", label: "对话", hint: "/v1/chat/completions" },
  { value: "images_generation", label: "生图", hint: "/v1/images/generations" },
  { value: "images_edits", label: "图片编辑", hint: "/v1/images/edits" },
];

export function RoutesPage() {
  const toast = useToast();
  const [routes, setRoutes] = useState<RouteInfo[]>([]);
  const [channels, setChannels] = useState<ChannelInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [search, setSearch] = useState("");
  const [formMode, setFormMode] = useState<"create" | "edit" | null>(null);
  const [editing, setEditing] = useState<RouteInfo | null>(null);
  const [form, setForm] = useState<RouteForm>(emptyForm);
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);
  const [togglingId, setTogglingId] = useState<number | null>(null);
  const [deleting, setDeleting] = useState<RouteInfo | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [upstreamModels, setUpstreamModels] = useState<string[]>([]);
  const [modelListLoading, setModelListLoading] = useState(false);
  const [modelListFailed, setModelListFailed] = useState(false);
  const [modelReloadKey, setModelReloadKey] = useState(0);

  const load = async () => {
    setLoading(true);
    setLoadError("");
    try {
      const [routeData, channelData] = await Promise.all([
        api.get<{ items: RouteInfo[] }>("/api/routes"),
        api.get<{ items: ChannelInfo[] }>("/api/channels"),
      ]);
      setRoutes(routeData.items ?? []);
      setChannels(channelData.items ?? []);
    } catch (err) {
      setLoadError(errorMessage(err));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  useEffect(() => {
    let active = true;
    setUpstreamModels([]);
    setModelListFailed(false);
    if (!formMode || !form.channelId) {
      setModelListLoading(false);
      return;
    }
    setModelListLoading(true);
    api
      .get<{ models: string[] }>(`/api/channels/${form.channelId}/models`)
      .then((data) => {
        if (!active) return;
        setUpstreamModels(Array.isArray(data.models) ? data.models : []);
      })
      .catch(() => {
        if (active) setModelListFailed(true);
      })
      .finally(() => {
        if (active) setModelListLoading(false);
      });
    return () => {
      active = false;
    };
  }, [formMode, form.channelId, modelReloadKey]);

  const filtered = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return routes;
    return routes.filter((route) =>
      [route.alias, route.upstream_model, route.channel_name, capabilityLabel(route.capability)]
        .join(" ")
        .toLowerCase()
        .includes(needle),
    );
  }, [routes, search]);

  const openCreate = () => {
    if (channels.length === 0) {
      toast.info("请先在「上游」页面添加一个上游");
      return;
    }
    setEditing(null);
    setUpstreamModels([]);
    setModelListFailed(false);
    setModelListLoading(true);
    setForm({ ...emptyForm, channelId: String(channels.find((channel) => channel.enabled)?.id ?? channels[0].id) });
    setFormError("");
    setFormMode("create");
  };

  const openEdit = (route: RouteInfo) => {
    setEditing(route);
    setUpstreamModels([]);
    setModelListFailed(false);
    setModelListLoading(true);
    setForm({
      alias: route.alias,
      capability: route.capability,
      upstreamModel: route.upstream_model,
      channelId: String(route.channel_id),
      priority: String(route.priority),
      enabled: route.enabled,
    });
    setFormError("");
    setFormMode("edit");
  };

  const closeForm = () => {
    if (saving) return;
    setFormMode(null);
    setEditing(null);
    setFormError("");
  };

  const modelListStatus = modelListLoading
    ? "正在获取上游模型列表…"
    : modelListFailed
      ? "未获取到模型列表，可直接手动输入。"
      : upstreamModels.length > 0
        ? `已获取 ${upstreamModels.length} 个模型，输入可筛选。`
        : "上游未返回模型列表，可直接手动输入。";

  const submitForm = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    const alias = form.alias.trim();
    const upstreamModel = form.upstreamModel.trim();
    if (!alias) {
      setFormError("请输入对外模型名");
      return;
    }
    if (!upstreamModel) {
      setFormError("请输入上游模型名");
      return;
    }
    if (!form.channelId) {
      setFormError("请选择上游");
      return;
    }
    const priority = Number(form.priority);
    if (!Number.isInteger(priority) || priority < -100000 || priority > 100000) {
      setFormError("优先级必须是 -100000 到 100000 之间的整数");
      return;
    }
    setSaving(true);
    setFormError("");
    const payload = {
      alias,
      capability: form.capability,
      upstream_model: upstreamModel,
      channel_id: Number(form.channelId),
      priority,
      enabled: form.enabled,
    };
    try {
      if (formMode === "create") {
        const result = await api.post<{ route: RouteInfo }>("/api/routes", payload);
        setRoutes((current) => sortRoutes([...current, result.route]));
        setChannels((current) => current.map((channel) => channel.id === result.route.channel_id ? { ...channel, route_count: channel.route_count + 1 } : channel));
        toast.success("模型路由已创建");
      } else if (editing) {
        const result = await api.patch<{ route: RouteInfo }>(`/api/routes/${editing.id}`, payload);
        setRoutes((current) => sortRoutes(current.map((route) => (route.id === editing.id ? result.route : route))));
        toast.success("模型路由已保存");
      }
      setFormMode(null);
      setEditing(null);
    } catch (err) {
      setFormError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const toggleEnabled = async (route: RouteInfo, next: boolean) => {
    setTogglingId(route.id);
    try {
      const result = await api.patch<{ route: RouteInfo }>(`/api/routes/${route.id}`, {
        alias: route.alias,
        capability: route.capability,
        upstream_model: route.upstream_model,
        channel_id: route.channel_id,
        priority: route.priority,
        enabled: next,
      });
      setRoutes((current) => sortRoutes(current.map((item) => (item.id === route.id ? result.route : item))));
      toast.success(next ? "模型路由已启用" : "模型路由已禁用");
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
      await api.delete(`/api/routes/${deleting.id}`);
      setRoutes((current) => current.filter((item) => item.id !== deleting.id));
      setChannels((current) => current.map((channel) => channel.id === deleting.channel_id ? { ...channel, route_count: Math.max(0, channel.route_count - 1) } : channel));
      toast.success("模型路由已删除");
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
        title="模型路由"
        description={
          <>
            同一模型 + 接口类型可以绑定多个上游。这里按 <strong>优先级（权重）从高到低</strong> 依次尝试；只有连接失败、429、5xx 或上游凭据错误会切换，等待超时默认不切换。
          </>
        }
        actions={
          <>
            <button type="button" className="btn btn-secondary" onClick={() => void load()} disabled={loading}>
              刷新
            </button>
            <button type="button" className="btn btn-primary" onClick={openCreate} disabled={channels.length === 0} title={channels.length === 0 ? "请先创建上游" : "新建模型路由"}>
              <Plus size={17} /> 新建路由
            </button>
          </>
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

      {channels.length === 0 && !loading && (
        <div className="notice notice-info">
          目前还没有上游。请先到「上游」页面添加一个 OpenAI 兼容服务。
        </div>
      )}

      <div className="route-toolbar">
        <div className="search-box">
          <Search size={17} />
          <input
            className="search-input"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="搜索模型、上游或上游模型名"
            aria-label="搜索模型路由"
          />
        </div>
        <span className="toolbar-count">{filtered.length} / {routes.length} 条路由</span>
      </div>

      <div className="panel">
        {loading ? (
          <LoadingBlock />
        ) : routes.length === 0 ? (
          <EmptyState
            icon={<Waypoints size={24} />}
            title="还没有模型路由"
            description="绑定一个对外模型名和上游模型名，客户端就可以使用这个模型名调用网关。"
            action={
              <button type="button" className="btn btn-primary" onClick={openCreate} disabled={channels.length === 0}>
                <Plus size={16} /> 新建第一条路由
              </button>
            }
          />
        ) : filtered.length === 0 ? (
          <EmptyState
            icon={<Search size={24} />}
            title="没有匹配的路由"
            description="换一个关键词，或清空搜索条件。"
            action={
              <button type="button" className="btn btn-secondary" onClick={() => setSearch("")}>
                清空搜索
              </button>
            }
          />
        ) : (
          <div className="table-wrap">
            <table className="data-table routes-table">
              <thead>
                <tr>
                  <th>对外模型</th>
                  <th>接口类型</th>
                  <th>上游</th>
                  <th>上游模型</th>
                  <th className="num">优先级（权重）</th>
                  <th>启用</th>
                  <th className="actions-col">操作</th>
                </tr>
              </thead>
              <tbody>
                {filtered.map((route) => (
                  <tr key={route.id} className={!route.enabled ? "row-disabled" : ""}>
                    <td>
                      <div className="cell-main mono strong">{route.alias}</div>
                    </td>
                    <td>
                      <span className={`cap-badge cap-${route.capability}`}>{capabilityLabel(route.capability)}</span>
                    </td>
                    <td>
                      <div className="cell-main">{route.channel_name}</div>
                      {!route.channel_enabled && <span className="warn-text">上游已停用</span>}
                    </td>
                    <td>
                      <code className="inline-code">{route.upstream_model}</code>
                    </td>
                    <td className="num">
                      <span className="priority-chip">{route.priority}</span>
                    </td>
                    <td>
                      <div className="toggle-cell">
                        <Toggle
                          checked={route.enabled}
                          label={`${route.enabled ? "禁用" : "启用"}路由 ${route.alias}`}
                          disabled={togglingId === route.id}
                          onChange={(next) => void toggleEnabled(route, next)}
                        />
                        <span className={route.enabled ? "status-text enabled" : "status-text"}>{route.enabled ? "启用" : "禁用"}</span>
                      </div>
                    </td>
                    <td className="actions-cell">
                      <button type="button" className="btn btn-ghost btn-sm" onClick={() => openEdit(route)}>
                        <Pencil size={15} /> 编辑
                      </button>
                      <button type="button" className="btn btn-ghost btn-sm danger-text" onClick={() => setDeleting(route)}>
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
          title={formMode === "create" ? "新建模型路由" : "编辑模型路由"}
          onClose={closeForm}
          size="lg"
          closeOnBackdrop={!saving}
          footer={
            <>
              <button type="button" className="btn btn-secondary" onClick={closeForm} disabled={saving}>
                取消
              </button>
              <button type="submit" form="route-form" className="btn btn-primary" disabled={saving}>
                {saving && <Loader2 size={16} className="spin" />}
                {formMode === "create" ? "创建路由" : "保存"}
              </button>
            </>
          }
        >
          <form id="route-form" className="form-stack" onSubmit={submitForm}>
            <div className="form-grid two">
              <label className="field">
                <span>对外模型名</span>
                <input
                  className="text-input mono"
                  value={form.alias}
                  onChange={(event) => setForm({ ...form, alias: event.target.value })}
                  placeholder="例如：deepseek-chat"
                  spellCheck={false}
                  autoFocus
                />
                <small>客户端请求体里的 model 字段使用这个名称。</small>
              </label>
              <label className="field">
                <span>接口类型</span>
                <select
                  className="text-input select-input"
                  value={form.capability}
                  onChange={(event) => setForm({ ...form, capability: event.target.value as Capability })}
                >
                  {capabilities.map((item) => (
                    <option key={item.value} value={item.value}>
                      {item.label} · {item.hint}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            <div className="form-grid two">
              <label className="field">
                <span>上游</span>
                <select
                  className="text-input select-input"
                  value={form.channelId}
                  onChange={(event) => {
                    setUpstreamModels([]);
                    setModelListFailed(false);
                    setModelListLoading(true);
                    setForm({ ...form, channelId: event.target.value });
                  }}
                >
                  {channels.map((channel) => (
                    <option key={channel.id} value={channel.id}>
                      {channel.name}{channel.enabled ? "" : "（已停用）"}
                    </option>
                  ))}
                </select>
              </label>
              <div className="field">
                <span>上游模型名</span>
                <ModelCombobox
                  id="route-upstream-model"
                  value={form.upstreamModel}
                  onChange={(value) => setForm({ ...form, upstreamModel: value })}
                  models={upstreamModels}
                  loading={modelListLoading}
                />
                <small>转发到上游时会把 model 改写为这个名称。</small>
                <small className={`model-list-status${modelListFailed ? " model-list-status-error" : ""}`}>
                  {modelListStatus}
                  {!modelListLoading && formMode && (
                    <button
                      type="button"
                      className="model-list-retry"
                      onClick={() => {
                        setUpstreamModels([]);
                        setModelListFailed(false);
                        setModelListLoading(true);
                        setModelReloadKey((value) => value + 1);
                      }}
                    >
                      {modelListFailed || upstreamModels.length === 0 ? "重试" : "刷新"}
                    </button>
                  )}
                </small>
              </div>
            </div>
            <div className="form-grid two">
              <label className="field">
                <span>优先级（权重）</span>
                <input
                  className="text-input"
                  type="number"
                  min={-100000}
                  max={100000}
                  step={1}
                  value={form.priority}
                  onChange={(event) => setForm({ ...form, priority: event.target.value })}
                />
                <small>数值越大越先使用。同一模型可以配置多条路由，失败后按从高到低依次尝试。</small>
              </label>
              <div className="field switch-field">
                <span>状态</span>
                <div className="checkbox-row compact">
                  <Toggle checked={form.enabled} label="启用模型路由" onChange={(next) => setForm({ ...form, enabled: next })} />
                  <div>
                    <strong>{form.enabled ? "启用" : "禁用"}</strong>
                    <small>禁用后该路由不参与选择。</small>
                  </div>
                </div>
              </div>
            </div>
            {formError && <div className="form-error">{formError}</div>}
          </form>
        </Modal>
      )}

      {deleting && (
        <ConfirmDialog
          title="删除模型路由"
          message={
            <>
              确定删除 <strong>{deleting.alias}</strong> 的「{capabilityLabel(deleting.capability)}」→ <strong>{deleting.channel_name}</strong> 路由吗？不会删除上游本身。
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

function sortRoutes(routes: RouteInfo[]): RouteInfo[] {
  return [...routes].sort((a, b) => {
    const byAlias = a.alias.localeCompare(b.alias);
    if (byAlias !== 0) return byAlias;
    const byCapability = a.capability.localeCompare(b.capability);
    if (byCapability !== 0) return byCapability;
    if (a.priority !== b.priority) return b.priority - a.priority;
    return a.id - b.id;
  });
}
