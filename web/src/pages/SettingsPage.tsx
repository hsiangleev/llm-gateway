import { useEffect, useState, type FormEvent } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  Clock,
  KeyRound,
  Loader2,
  LockKeyhole,
  LogOut,
  Monitor,
  RefreshCw,
  RotateCcw,
  ShieldCheck,
} from "lucide-react";
import { api, type AuthState, type SetupData, type TrustedDevice } from "../api";
import { useAuth } from "../auth";
import { ConfirmDialog, Modal } from "../components/Modal";
import { RecoveryCodesPanel } from "../components/RecoveryCodes";
import { CopyButton, EmptyState, PageHeader, Spinner } from "../components/ui";
import { errorMessage, formatDateTime, formatRemaining, shortUserAgent } from "../utils";
import { useToast } from "../toast";

type SessionAction = "logout" | "logout-device" | "revoke-all";

const sessionActions: Record<
  SessionAction,
  { title: string; message: string; confirmLabel: string; endpoint: string; danger: boolean; success: string }
> = {
  logout: {
    title: "退出登录",
    message: "只结束当前的 12 小时管理会话，保留这个浏览器 7 天内免 TOTP 的设备信任。",
    confirmLabel: "退出登录",
    endpoint: "/api/auth/logout",
    danger: false,
    success: "已退出登录，此设备信任仍保留",
  },
  "logout-device": {
    title: "退出并撤销此设备",
    message: "结束当前管理会话，同时撤销当前浏览器的免 TOTP 设备信任。其他设备不受影响。",
    confirmLabel: "退出并撤销",
    endpoint: "/api/auth/logout-and-revoke-device",
    danger: true,
    success: "已退出并撤销此设备信任",
  },
  "revoke-all": {
    title: "撤销全部设备并退出",
    message: "撤销所有设备的免 TOTP 信任，并让全部管理员登录会话立即失效。你当前也会被退出。",
    confirmLabel: "全部撤销并退出",
    endpoint: "/api/auth/devices/revoke-all",
    danger: true,
    success: "已撤销全部设备与登录会话",
  },
};

export function SettingsPage() {
  const { state, acceptState } = useAuth();
  const toast = useToast();
  const [devices, setDevices] = useState<TrustedDevice[]>([]);
  const [devicesLoading, setDevicesLoading] = useState(true);
  const [devicesError, setDevicesError] = useState("");
  const [passwordOpen, setPasswordOpen] = useState(false);
  const [regenOpen, setRegenOpen] = useState(false);
  const [rebindOpen, setRebindOpen] = useState(false);
  const [sessionAction, setSessionAction] = useState<SessionAction | null>(null);
  const [sessionBusy, setSessionBusy] = useState(false);

  const loadDevices = async () => {
    setDevicesLoading(true);
    setDevicesError("");
    try {
      const data = await api.get<{ devices: TrustedDevice[] }>("/api/auth/devices");
      setDevices(data.devices ?? []);
    } catch (err) {
      setDevicesError(errorMessage(err));
    } finally {
      setDevicesLoading(false);
    }
  };

  useEffect(() => {
    void loadDevices();
  }, []);

  const confirmSessionAction = async () => {
    if (!sessionAction || sessionBusy) return;
    const spec = sessionActions[sessionAction];
    setSessionBusy(true);
    try {
      const data = await api.post<{ state: AuthState }>(spec.endpoint, {});
      setSessionAction(null);
      acceptState(data.state);
      toast.success(spec.success);
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setSessionBusy(false);
    }
  };

  return (
    <div className="page">
      <PageHeader
        title="设置"
        description="管理管理员密码、TOTP 身份验证、恢复码和登录设备。所有操作都受当前 12 小时管理会话保护。"
      />

      {state?.recovery_login && (
        <div className="notice notice-warning">
          <AlertTriangle size={16} /> 你正在使用一次性恢复码登录。建议现在重新绑定 TOTP，并保存新的恢复码。
        </div>
      )}

      <div className="settings-grid">
        <section className="panel settings-card">
          <div className="panel-head">
            <div className="panel-title-wrap">
              <span className="panel-icon"><KeyRound size={18} /></span>
              <div>
                <div className="panel-title">管理员账号</div>
                <div className="panel-subtitle">账号信息与二次验证</div>
              </div>
            </div>
            <span className="success-chip"><CheckCircle2 size={13} /> TOTP</span>
          </div>
          <div className="settings-body">
            <dl className="settings-list">
              <div><dt>管理员账号</dt><dd>{state?.username ?? "—"}</dd></div>
              <div><dt>登录密码</dt><dd>Argon2id 哈希保存</dd></div>
              <div><dt>TOTP 身份验证</dt><dd>{state?.totp_enabled ? "已启用" : "未启用"}</dd></div>
              <div><dt>未使用恢复码</dt><dd><strong>{state?.recovery_codes_remaining ?? 0}</strong> 个</dd></div>
            </dl>
            <div className="settings-actions">
              <button type="button" className="btn btn-secondary" onClick={() => setPasswordOpen(true)}>
                <LockKeyhole size={16} /> 更换密码
              </button>
              <button type="button" className="btn btn-secondary" onClick={() => setRegenOpen(true)}>
                <RotateCcw size={16} /> 重新生成恢复码
              </button>
              <button type="button" className="btn btn-secondary" onClick={() => setRebindOpen(true)}>
                <ShieldCheck size={16} /> 重新绑定 TOTP
              </button>
            </div>
          </div>
        </section>

        <section className="panel settings-card">
          <div className="panel-head">
            <div className="panel-title-wrap">
              <span className="panel-icon"><LogOut size={18} /></span>
              <div>
                <div className="panel-title">会话与设备</div>
                <div className="panel-subtitle">12 小时登录会话 · 7 天设备信任</div>
              </div>
            </div>
          </div>
          <div className="settings-body">
            <div className="session-bars">
              <div className="session-box">
                <div className="session-box-label"><Clock size={15} /> 当前管理会话</div>
                <div className="session-box-value">{formatRemaining(state?.session_expires_at)}</div>
                <div className="session-box-sub">到期时间 {formatDateTime(state?.session_expires_at)}</div>
              </div>
              <div className="session-box">
                <div className="session-box-label"><ShieldCheck size={15} /> 此设备免 TOTP</div>
                <div className="session-box-value">{formatRemaining(state?.trust_expires_at)}</div>
                <div className="session-box-sub">到期时间 {formatDateTime(state?.trust_expires_at)}</div>
              </div>
            </div>
            <div className="settings-actions session-actions">
              <button type="button" className="btn btn-secondary" onClick={() => setSessionAction("logout")}>
                <LogOut size={16} /> 退出登录
              </button>
              <button type="button" className="btn btn-outline-danger" onClick={() => setSessionAction("logout-device")}>
                退出并撤销此设备
              </button>
              <button type="button" className="btn btn-danger" onClick={() => setSessionAction("revoke-all")}>
                撤销全部设备并退出
              </button>
            </div>
          </div>
        </section>
      </div>

      <section className="panel">
        <div className="panel-head">
          <div>
            <div className="panel-title">免 TOTP 的可信设备</div>
            <div className="panel-subtitle">每次成功输入 TOTP 或恢复码，会把该浏览器信任延长到新的 7 天；普通密码登录不会延长。</div>
          </div>
          <button type="button" className="btn btn-secondary btn-sm" onClick={() => void loadDevices()} disabled={devicesLoading}>
            {devicesLoading ? <Spinner size={15} /> : <RefreshCw size={15} />}
            刷新
          </button>
        </div>
        {devicesError && (
          <div className="notice notice-danger inline-error">
            <span>{devicesError}</span>
            <button type="button" className="btn btn-secondary btn-sm" onClick={() => void loadDevices()}>重试</button>
          </div>
        )}
        {devicesLoading && devices.length === 0 ? (
          <div className="loading-block"><Spinner /><span>正在读取设备…</span></div>
        ) : devices.length === 0 ? (
          <EmptyState icon={<Monitor size={24} />} title="没有可信设备" description="完成一次 TOTP 或恢复码验证后，这个浏览器会出现在这里。" />
        ) : (
          <div className="device-list">
            {devices.map((device) => (
              <div key={device.id} className={`device-card${device.current ? " current" : ""}`}>
                <div className="device-icon"><Monitor size={19} /></div>
                <div className="device-main">
                  <div className="device-title">
                    <strong>{shortUserAgent(device.user_agent)}</strong>
                    {device.current && <span className="current-chip">当前设备</span>}
                  </div>
                  <div className="device-meta">
                    <span>IP {device.ip || "未知"}</span>
                    <span>验证于 {formatDateTime(device.created_at)}</span>
                    <span>最近使用 {formatDateTime(device.last_used_at)}</span>
                  </div>
                </div>
                <div className="device-expiry">
                  <span>免 TOTP 至</span>
                  <strong>{formatDateTime(device.expires_at)}</strong>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      {passwordOpen && <ChangePasswordModal onClose={() => setPasswordOpen(false)} />}
      {regenOpen && <RegenerateRecoveryModal onClose={() => setRegenOpen(false)} />}
      {rebindOpen && <RebindTOTPModal onClose={() => setRebindOpen(false)} />}

      {sessionAction && (
        <ConfirmDialog
          title={sessionActions[sessionAction].title}
          message={sessionActions[sessionAction].message}
          confirmLabel={sessionActions[sessionAction].confirmLabel}
          danger={sessionActions[sessionAction].danger}
          busy={sessionBusy}
          onConfirm={() => void confirmSessionAction()}
          onClose={() => setSessionAction(null)}
        />
      )}
    </div>
  );
}

function ChangePasswordModal({ onClose }: { onClose: () => void }) {
  const { refresh } = useAuth();
  const toast = useToast();
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    if (newPassword.length < 10) {
      setError("新密码至少需要 10 个字符");
      return;
    }
    if (newPassword !== confirmPassword) {
      setError("两次输入的新密码不一致");
      return;
    }
    if (newPassword === currentPassword) {
      setError("新密码不能与当前密码相同");
      return;
    }
    setSaving(true);
    setError("");
    try {
      await api.put("/api/auth/password", { current_password: currentPassword, new_password: newPassword });
      toast.success("密码已修改，请使用新密码重新登录");
      onClose();
      await refresh();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      title="更换管理员密码"
      size="sm"
      onClose={saving ? () => undefined : onClose}
      closeOnBackdrop={!saving}
      footer={
        <>
          <button type="button" className="btn btn-secondary" onClick={onClose} disabled={saving}>取消</button>
          <button type="submit" form="password-form" className="btn btn-primary" disabled={saving}>
            {saving && <Loader2 size={16} className="spin" />} 更换密码
          </button>
        </>
      }
    >
      <form id="password-form" className="form-stack" onSubmit={submit}>
        <div className="notice notice-warning">
          修改密码后，所有已登录会话和已信任设备都会立即失效，需要用新密码重新登录并完成 TOTP 验证。
        </div>
        <label className="field">
          <span>当前密码</span>
          <input className="text-input" type="password" value={currentPassword} onChange={(event) => setCurrentPassword(event.target.value)} autoComplete="current-password" autoFocus />
        </label>
        <label className="field">
          <span>新密码</span>
          <input className="text-input" type="password" value={newPassword} onChange={(event) => setNewPassword(event.target.value)} autoComplete="new-password" placeholder="至少 10 个字符" />
        </label>
        <label className="field">
          <span>确认新密码</span>
          <input className="text-input" type="password" value={confirmPassword} onChange={(event) => setConfirmPassword(event.target.value)} autoComplete="new-password" />
        </label>
        {error && <div className="form-error">{error}</div>}
      </form>
    </Modal>
  );
}

function RegenerateRecoveryModal({ onClose }: { onClose: () => void }) {
  const { refresh } = useAuth();
  const toast = useToast();
  const [password, setPassword] = useState("");
  const [codes, setCodes] = useState<string[] | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    setSaving(true);
    setError("");
    try {
      const data = await api.post<{ recovery_codes: string[] }>("/api/auth/recovery-codes/regenerate", { password });
      setCodes(data.recovery_codes);
      setPassword("");
      await refresh();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const closeAndNotify = () => {
    if (codes) toast.success("恢复码已更新");
    onClose();
  };

  return (
    <Modal
      title={codes ? "新的恢复码" : "重新生成恢复码"}
      size="lg"
      onClose={saving ? () => undefined : closeAndNotify}
      closeOnBackdrop={!saving && !codes}
      footer={
        codes ? (
          <button type="button" className="btn btn-primary" onClick={closeAndNotify}>我已保存，关闭</button>
        ) : (
          <>
            <button type="button" className="btn btn-secondary" onClick={onClose} disabled={saving}>取消</button>
            <button type="submit" form="regen-form" className="btn btn-primary" disabled={saving}>
              {saving && <Loader2 size={16} className="spin" />} 生成新恢复码
            </button>
          </>
        )
      }
    >
      {codes ? (
        <>
          <div className="notice notice-warning">旧恢复码已全部作废。请保存下面这组新恢复码，关闭后不再显示。</div>
          <RecoveryCodesPanel codes={codes} />
        </>
      ) : (
        <form id="regen-form" className="form-stack" onSubmit={submit}>
          <div className="notice notice-info">生成新恢复码会立即作废所有未使用的旧恢复码，但不会影响当前 TOTP 密钥。</div>
          <label className="field">
            <span>当前密码</span>
            <input className="text-input" type="password" value={password} onChange={(event) => setPassword(event.target.value)} autoComplete="current-password" autoFocus />
          </label>
          {error && <div className="form-error">{error}</div>}
        </form>
      )}
    </Modal>
  );
}

function RebindTOTPModal({ onClose }: { onClose: () => void }) {
  const { state, acceptState, refresh } = useAuth();
  const toast = useToast();
  const [stage, setStage] = useState<"start" | "setup" | "codes">("start");
  const [password, setPassword] = useState("");
  const [recoveryCode, setRecoveryCode] = useState("");
  const [setup, setSetup] = useState<SetupData | null>(null);
  const [code, setCode] = useState("");
  const [newCodes, setNewCodes] = useState<string[] | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  const startRebind = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    setSaving(true);
    setError("");
    try {
      const data = await api.post<SetupData>("/api/auth/totp/rebind/start", {
        password,
        recovery_code: recoveryCode,
      });
      setSetup(data);
      setPassword("");
      setRecoveryCode("");
      setStage("setup");
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const confirmRebind = async (event: FormEvent) => {
    event.preventDefault();
    if (saving || code.length !== 6) return;
    setSaving(true);
    setError("");
    try {
      const data = await api.post<{ state: AuthState; recovery_codes: string[] }>("/api/auth/totp/rebind/confirm", { code });
      setNewCodes(data.recovery_codes);
      setStage("codes");
      acceptState(data.state);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const handleClose = () => {
    if (saving) return;
    onClose();
    if (stage === "codes") {
      toast.success("TOTP 已重新绑定，其他设备和会话已失效");
    }
    if (stage === "setup") {
      void refresh();
    }
  };

  return (
    <Modal
      title={
        stage === "start" ? "重新绑定 TOTP" : stage === "setup" ? "扫描新的二维码" : "TOTP 已更新"
      }
      size={stage === "setup" ? "lg" : "md"}
      onClose={handleClose}
      closeOnBackdrop={!saving && stage !== "setup"}
      footer={
        stage === "start" ? (
          <>
            <button type="button" className="btn btn-secondary" onClick={handleClose} disabled={saving}>取消</button>
            <button type="submit" form="rebind-start-form" className="btn btn-primary" disabled={saving || !password || !recoveryCode.trim()}>
              {saving && <Loader2 size={16} className="spin" />} 获取新二维码
            </button>
          </>
        ) : stage === "setup" ? (
          <>
            <button type="button" className="btn btn-secondary" onClick={handleClose} disabled={saving}>稍后继续</button>
            <button type="submit" form="rebind-confirm-form" className="btn btn-primary" disabled={saving || code.length !== 6}>
              {saving && <Loader2 size={16} className="spin" />} 确认新 TOTP
            </button>
          </>
        ) : (
          <button type="button" className="btn btn-primary" onClick={handleClose}>我已保存，关闭</button>
        )
      }
    >
      {stage === "start" && (
        <>
          <div className="notice notice-warning">
            此操作需要消耗一个恢复码。启动后会立即生成新的 TOTP 密钥，但在你输入新验证码确认前，旧 TOTP 仍然有效。确认成功后，其他所有设备和登录会话都会被撤销。
          </div>
          <form id="rebind-start-form" className="form-stack" onSubmit={startRebind}>
            <label className="field">
              <span>当前密码</span>
              <input
                className="text-input"
                type="password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                autoComplete="current-password"
                autoFocus
              />
            </label>
            <label className="field">
              <span>一个未使用的恢复码</span>
              <input
                className="text-input code-text"
                value={recoveryCode}
                onChange={(event) => setRecoveryCode(event.target.value.toUpperCase())}
                placeholder="ABCD-EFGH-JKLM"
                autoComplete="off"
              />
              <small>当前剩余 {state?.recovery_codes_remaining ?? 0} 个。若已用完，可先用其他恢复方式登录后重新生成。</small>
            </label>
            {error && <div className="form-error">{error}</div>}
          </form>
        </>
      )}
      {stage === "setup" && setup && (
        <>
          <div className="notice notice-info">输入新身份验证器中的 6 位验证码完成确认。若现在放弃，已消耗的恢复码不会退回，旧 TOTP 仍然有效。</div>
          <div className="qr-panel compact">
            <img src={setup.qr_data_url} alt="新 TOTP 绑定二维码" width={196} height={196} />
            <div className="qr-side">
              <div className="qr-caption">手动输入新密钥</div>
              <code className="secret-box">{setup.secret}</code>
              <CopyButton text={setup.secret} label="复制密钥" className="btn btn-secondary btn-sm" />
            </div>
          </div>
          <form id="rebind-confirm-form" className="auth-form" onSubmit={confirmRebind}>
            <label className="field">
              <span>新身份验证器的 6 位验证码</span>
              <input
                className="code-input"
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                value={code}
                onChange={(event) => setCode(event.target.value.replace(/\D/g, "").slice(0, 6))}
                placeholder="000000"
                autoFocus
              />
            </label>
            {error && <div className="form-error">{error}</div>}
          </form>
        </>
      )}
      {stage === "codes" && newCodes && (
        <>
          <div className="notice notice-success">新的 TOTP 已生效，所有旧恢复码已作废。请保存这组新恢复码。</div>
          <RecoveryCodesPanel codes={newCodes} />
        </>
      )}
    </Modal>
  );
}
