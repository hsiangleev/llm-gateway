import { useEffect, useState, type FormEvent } from "react";
import { Eye, EyeOff, KeyRound, Loader2, Pencil, Plus, Trash2 } from "lucide-react";
import { api, type ApiKeyInfo } from "../api";
import { ConfirmDialog, Modal } from "../components/Modal";
import { PageHeader, EmptyState, LoadingBlock, Toggle, CopyButton } from "../components/ui";
import { copyToClipboard, errorMessage, formatDateTime } from "../utils";
import { useToast } from "../toast";

type KeyFormMode = "create" | "edit" | null;

export function KeysPage() {
  const toast = useToast();
  const [keys, setKeys] = useState<ApiKeyInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [revealed, setRevealed] = useState<Record<number, string>>({});
  const [revealingId, setRevealingId] = useState<number | null>(null);
  const [copyingId, setCopyingId] = useState<number | null>(null);
  const [togglingId, setTogglingId] = useState<number | null>(null);
  const [formMode, setFormMode] = useState<KeyFormMode>(null);
  const [editing, setEditing] = useState<ApiKeyInfo | null>(null);
  const [name, setName] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState<ApiKeyInfo | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [secretModal, setSecretModal] = useState<{ name: string; secret: string; generated: boolean } | null>(null);

  const load = async () => {
    setLoading(true);
    setLoadError("");
    try {
      const data = await api.get<{ items: ApiKeyInfo[] }>("/api/keys");
      setKeys(data.items ?? []);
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
    setName("");
    setEnabled(true);
    setFormError("");
    setFormMode("create");
  };

  const openEdit = (key: ApiKeyInfo) => {
    setEditing(key);
    setName(key.name);
    setEnabled(key.enabled);
    setFormError("");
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
    const trimmed = name.trim();
    if (!trimmed) {
      setFormError("请输入 Key 名称");
      return;
    }
    setSaving(true);
    setFormError("");
    try {
      if (formMode === "create") {
        const result = await api.post<{ key: ApiKeyInfo; secret: string }>("/api/keys", { name: trimmed });
        setKeys((current) => [result.key, ...current]);
        setFormMode(null);
        setSecretModal({ name: result.key.name, secret: result.secret, generated: true });
      } else if (editing) {
        const result = await api.patch<{ key: ApiKeyInfo }>(`/api/keys/${editing.id}`, { name: trimmed, enabled });
        setKeys((current) => current.map((item) => (item.id === editing.id ? result.key : item)));
        setFormMode(null);
        setEditing(null);
        toast.success("API Key 已更新");
      }
    } catch (err) {
      setFormError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const fetchSecret = async (key: ApiKeyInfo, remember: boolean): Promise<string | null> => {
    if (revealed[key.id]) return revealed[key.id];
    if (remember) setRevealingId(key.id);
    else setCopyingId(key.id);
    try {
      const result = await api.post<{ secret: string }>(`/api/keys/${key.id}/reveal`);
      if (remember) setRevealed((current) => ({ ...current, [key.id]: result.secret }));
      return result.secret;
    } catch (err) {
      toast.error(errorMessage(err));
      return null;
    } finally {
      if (remember) setRevealingId(null);
      else setCopyingId(null);
    }
  };

  const toggleReveal = async (key: ApiKeyInfo) => {
    if (revealed[key.id]) {
      setRevealed((current) => {
        const next = { ...current };
        delete next[key.id];
        return next;
      });
      return;
    }
    await fetchSecret(key, true);
  };

  const copyKey = async (key: ApiKeyInfo) => {
    // Copying must not reveal the secret in the table UI.
    const secret = await fetchSecret(key, false);
    if (!secret) return;
    const ok = await copyToClipboard(secret);
    if (ok) toast.success("完整 Key 已复制");
    else toast.error("复制失败，请手动选择文本");
  };

  const toggleEnabled = async (key: ApiKeyInfo, next: boolean) => {
    setTogglingId(key.id);
    try {
      const result = await api.patch<{ key: ApiKeyInfo }>(`/api/keys/${key.id}`, { enabled: next });
      setKeys((current) => current.map((item) => (item.id === key.id ? result.key : item)));
      toast.success(next ? "API Key 已启用" : "API Key 已禁用");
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
      await api.delete(`/api/keys/${deleting.id}`);
      setKeys((current) => current.filter((item) => item.id !== deleting.id));
      setRevealed((current) => {
        const next = { ...current };
        delete next[deleting.id];
        return next;
      });
      toast.success("API Key 已删除");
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
        title="API Key"
        description="调用 /v1 接口时使用 Authorization: Bearer <Key>。完整 Key 加密保存，管理员随时可以查看，删除后不可恢复。"
        actions={
          <button type="button" className="btn btn-primary" onClick={openCreate}>
            <Plus size={17} /> 新建 API Key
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
            <div className="panel-title">本地 API Keys</div>
            <div className="panel-subtitle">没有额度限制；禁用或删除后可立即阻止继续调用。</div>
          </div>
          <span className="count-chip">{keys.length} 个</span>
        </div>
        {loading ? (
          <LoadingBlock />
        ) : keys.length === 0 ? (
          <EmptyState
            icon={<KeyRound size={24} />}
            title="还没有 API Key"
            description="创建一个 Key，用来调用对话、生图和图片编辑接口。"
            action={
              <button type="button" className="btn btn-primary" onClick={openCreate}>
                <Plus size={16} /> 新建 API Key
              </button>
            }
          />
        ) : (
          <div className="table-wrap">
            <table className="data-table keys-table">
              <thead>
                <tr>
                  <th>Key</th>
                  <th>启用</th>
                  <th>创建时间</th>
                  <th>最近使用</th>
                  <th className="actions-col">操作</th>
                </tr>
              </thead>
              <tbody>
                {keys.map((key) => {
                  const secret = revealed[key.id];
                  return (
                    <tr key={key.id}>
                      <td>
                        <div className="key-cell">
                          <div className="key-name">{key.name}</div>
                          <div className="key-secret-line">
                            <code className={secret ? "revealed" : ""}>{secret ?? `${key.prefix}••••••••••••`}</code>
                            <button
                              type="button"
                              className="icon-btn small"
                              title={secret ? "隐藏完整 Key" : "显示完整 Key"}
                              aria-label={secret ? "隐藏完整 Key" : "显示完整 Key"}
                              onClick={() => void toggleReveal(key)}
                              disabled={revealingId === key.id || copyingId === key.id}
                            >
                              {revealingId === key.id ? <Loader2 size={14} className="spin" /> : secret ? <EyeOff size={15} /> : <Eye size={15} />}
                            </button>
                            <button
                              type="button"
                              className="icon-btn small"
                              title="复制完整 Key"
                              aria-label="复制完整 Key"
                              onClick={() => void copyKey(key)}
                              disabled={revealingId === key.id || copyingId === key.id}
                            >
                              {copyingId === key.id ? <Loader2 size={14} className="spin" /> : <CopyIcon />}
                            </button>
                          </div>
                        </div>
                      </td>
                      <td>
                        <div className="toggle-cell">
                          <Toggle
                            checked={key.enabled}
                            label={`${key.enabled ? "禁用" : "启用"} API Key ${key.name}`}
                            disabled={togglingId === key.id}
                            onChange={(next) => void toggleEnabled(key, next)}
                          />
                          <span className={key.enabled ? "status-text enabled" : "status-text"}>{key.enabled ? "启用" : "禁用"}</span>
                        </div>
                      </td>
                      <td className="muted-cell">{formatDateTime(key.created_at)}</td>
                      <td className="muted-cell">{formatDateTime(key.last_used_at)}</td>
                      <td className="actions-cell">
                        <button type="button" className="btn btn-ghost btn-sm" onClick={() => openEdit(key)}>
                          <Pencil size={15} /> 编辑
                        </button>
                        <button type="button" className="btn btn-ghost btn-sm danger-text" onClick={() => setDeleting(key)}>
                          <Trash2 size={15} /> 删除
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {formMode && (
        <Modal
          title={formMode === "create" ? "新建 API Key" : "编辑 API Key"}
          onClose={closeForm}
          size="sm"
          footer={
            <>
              <button type="button" className="btn btn-secondary" onClick={closeForm} disabled={saving}>
                取消
              </button>
              <button type="submit" form="key-form" className="btn btn-primary" disabled={saving}>
                {saving && <Loader2 size={16} className="spin" />}
                {formMode === "create" ? "生成 Key" : "保存"}
              </button>
            </>
          }
        >
          <form id="key-form" className="form-stack" onSubmit={submitForm}>
            <label className="field">
              <span>名称</span>
              <input
                className="text-input"
                value={name}
                onChange={(event) => setName(event.target.value)}
                placeholder="例如：个人电脑 / 图片脚本"
                maxLength={80}
                autoFocus
              />
              <small>只用于后台辨识，建议写清使用场景。</small>
            </label>
            {formMode === "edit" && (
              <div className="checkbox-row">
                <Toggle checked={enabled} label="启用 API Key" onChange={setEnabled} />
                <div>
                  <strong>{enabled ? "已启用" : "已禁用"}</strong>
                  <small>禁用后此 Key 的请求会立即被拒绝。</small>
                </div>
              </div>
            )}
            {formError && <div className="form-error">{formError}</div>}
          </form>
        </Modal>
      )}

      {secretModal && (
        <Modal
          title={secretModal.generated ? "API Key 已生成" : "完整 API Key"}
          onClose={() => setSecretModal(null)}
          size="md"
          footer={<button type="button" className="btn btn-primary" onClick={() => setSecretModal(null)}>完成</button>}
        >
          <div className="secret-result">
            <p>这是 <strong>{secretModal.name}</strong> 的完整 Key。以后随时可以在这里点击眼睛图标再次查看。</p>
            <div className="secret-field">
              <code>{secretModal.secret}</code>
              <CopyButton text={secretModal.secret} label="复制" className="btn btn-secondary btn-sm" />
            </div>
            <div className="notice notice-warning">
              请像对待密码一样保管。任何拿到它的人都可以使用你的上游账户配额。
            </div>
          </div>
        </Modal>
      )}

      {deleting && (
        <ConfirmDialog
          title="删除 API Key"
          message={
            labelConfirm("确定删除", deleting.name, "吗？删除后无法恢复，使用它的客户端将立即无法调用接口。历史请求记录会保留 Key 名称快照。")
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

function labelConfirm(before: string, name: string, after: string) {
  return (
    <>
      {before} <strong>{name}</strong> {after}
    </>
  );
}

function CopyIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect width="14" height="14" x="8" y="8" rx="2" ry="2" />
      <path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2" />
    </svg>
  );
}
