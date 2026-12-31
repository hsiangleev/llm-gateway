import { useEffect, useState, type FormEvent } from "react";
import {
  ArrowRight,
  BarChart3,
  CheckCircle2,
  Fingerprint,
  Image,
  KeyRound,
  Loader2,
  LockKeyhole,
  RefreshCw,
  Server,
  ShieldCheck,
} from "lucide-react";
import { ApiError, api, type AuthState, type SetupData } from "../api";
import { useAuth } from "../auth";
import { errorMessage } from "../utils";
import { RecoveryCodesPanel } from "../components/RecoveryCodes";
import { CopyButton, Spinner } from "../components/ui";
import {
  describePasskeyError,
  getPasskeyCredential,
  passkeysSupported,
  type PasskeyLoginBeginResponse,
} from "../passkey";

const storyPoints = [
  { icon: ShieldCheck, title: "TOTP + 通行密钥", text: "通行密钥按需启用；TOTP 和恢复码始终保留。" },
  { icon: Server, title: "优先级故障切换", text: "同一模型多个上游，按优先级依次尝试，超时默认不切换。" },
  { icon: BarChart3, title: "按 Key 统计", text: "只记录请求元数据和 Token 用量，不保存对话正文。" },
];

export function AuthScreen() {
  const { state, refresh, acceptState } = useAuth();
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [setup, setSetup] = useState<SetupData | null>(null);
  const [setupLoading, setSetupLoading] = useState(false);
  const [setupError, setSetupError] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [username, setUsername] = useState(state?.username ?? "admin");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [useRecoveryCode, setUseRecoveryCode] = useState(false);
  const [passkeyNotice, setPasskeyNotice] = useState("");
  const canUsePasskey = passkeysSupported();

  useEffect(() => {
    setError("");
    setCode("");
    setUseRecoveryCode(false);
    setPasskeyNotice("");
  }, [state?.stage]);

  useEffect(() => {
    if (state?.stage !== "pending_setup" || setup || setupLoading || recoveryCodes) return;
    if (setupError) return;
    setSetupLoading(true);
    api
      .post<SetupData>("/api/auth/totp/setup", {}, false)
      .then((data) => {
        setSetup(data);
      })
      .catch((err) => {
        if (err instanceof ApiError && err.status === 409) {
          setError("登录验证已超时，请重新输入管理员密码");
          void refresh();
        } else {
          setSetupError(errorMessage(err));
        }
      })
      .finally(() => {
        setSetupLoading(false);
      });
  }, [state?.stage, setup, setupLoading, setupError, recoveryCodes]);

  const handleExpiredPending = (err: unknown): boolean => {
    if (
      err instanceof ApiError &&
      err.status === 409 &&
      (err.code === "pending_totp_required" || err.code === "pending_setup_required")
    ) {
      setError("登录验证已超时，请重新输入管理员密码");
      void refresh();
      return true;
    }
    if (err instanceof ApiError && err.status === 401 && err.code === "verification_locked") {
      void refresh();
      return true;
    }
    return false;
  };

  const submitPassword = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || passkeyBusy) return;
    setError("");
    setBusy(true);
    try {
      const next = await api.post<AuthState>("/api/auth/login", { username, password }, false);
      setPassword("");
      setSetup(null);
      setSetupError("");
      setRecoveryCodes(null);
      acceptState(next);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const retrySetup = () => {
    setSetupError("");
    setSetup(null);
  };

  const submitSetup = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || passkeyBusy || code.length !== 6) return;
    setError("");
    setBusy(true);
    try {
      const result = await api.post<{ state: AuthState; recovery_codes: string[] }>(
        "/api/auth/totp/setup/confirm",
        { code },
        false,
      );
      setCode("");
      setRecoveryCodes(result.recovery_codes);
    } catch (err) {
      if (!handleExpiredPending(err)) setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const submitTOTP = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || passkeyBusy || code.length !== 6) return;
    setError("");
    setBusy(true);
    try {
      await api.post<{ state: AuthState }>("/api/auth/totp/verify", { code }, false);
      setCode("");
      await refresh();
    } catch (err) {
      if (!handleExpiredPending(err)) setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const submitRecovery = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || passkeyBusy || !code.trim()) return;
    setError("");
    setBusy(true);
    try {
      await api.post<{ state: AuthState }>("/api/auth/recovery/verify", { code }, false);
      setCode("");
      await refresh();
    } catch (err) {
      if (!handleExpiredPending(err)) setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const submitPasskey = async () => {
    if (busy || passkeyBusy) return;
    setError("");
    setPasskeyNotice("");
    if (!canUsePasskey) {
      setPasskeyNotice("当前页面不是 HTTPS 安全上下文，或浏览器不支持通行密钥。请使用 TOTP 或恢复码。");
      return;
    }
    setPasskeyBusy(true);
    try {
      const begin = await api.post<PasskeyLoginBeginResponse>("/api/auth/passkeys/login/begin", {}, false);
      let credential;
      try {
        credential = await getPasskeyCredential(begin.options.publicKey);
      } catch (err) {
        const info = describePasskeyError(err);
        if (info.cancelled) {
          setPasskeyNotice(`${info.message}。仍可使用 TOTP 或恢复码。`);
        } else {
          setError(info.message);
        }
        return;
      }
      await api.post<{ state: AuthState }>(
        "/api/auth/passkeys/login/complete",
        { ceremony_id: begin.ceremony_id, credential },
        false,
      );
      await refresh();
    } catch (err) {
      if (!handleExpiredPending(err)) setError(errorMessage(err));
    } finally {
      setPasskeyBusy(false);
    }
  };

  const enterConsole = async () => {
    setBusy(true);
    await refresh();
    setBusy(false);
  };

  return (
    <div className="auth-screen">
      <section className="auth-story">
        <div className="auth-brand">
          <div className="brand-mark large">
            <KeyRound size={24} strokeWidth={2.4} />
          </div>
          <div>
            <div className="brand-name light">LLM Gateway</div>
            <div className="brand-sub light">private relay console</div>
          </div>
        </div>
        <div className="auth-story-copy">
          <span className="story-kicker">ONE PRIVATE GATEWAY</span>
          <h1>
            把模型、Key 和用量
            <br />
            收进一个简单的控制台。
          </h1>
          <p>面向个人使用的 OpenAI 兼容网关：对话、生图、图片编辑，一个地址全部接好。</p>
        </div>
        <div className="story-points">
          {storyPoints.map(({ icon: Icon, title, text }) => (
            <div key={title} className="story-point">
              <div className="story-point-icon">
                <Icon size={18} />
              </div>
              <div>
                <strong>{title}</strong>
                <span>{text}</span>
              </div>
            </div>
          ))}
        </div>
        <div className="story-foot">
          <ShieldCheck size={15} />
          <span>HTTPS-only admin console · 元数据日志</span>
        </div>
      </section>

      <section className="auth-panel">
        <div className="auth-card">
          {recoveryCodes ? (
            <div className="auth-step auth-codes-step">
              <div className="step-icon success">
                <CheckCircle2 size={26} />
              </div>
              <h2>身份验证已启用</h2>
              <p className="step-desc">最后一次确认：保存下面的恢复码，然后进入后台。</p>
              <RecoveryCodesPanel codes={recoveryCodes} />
              <button type="button" className="btn btn-primary btn-block" onClick={enterConsole} disabled={busy}>
                {busy ? <Spinner size={17} /> : <ArrowRight size={17} />}
                我已保存，进入后台
              </button>
            </div>
          ) : state?.stage === "pending_setup" ? (
            <div className="auth-step">
              <div className="step-badge">STEP 2 / 2 · 首次设置</div>
              <h2>绑定身份验证器</h2>
              <p className="step-desc">使用支持 TOTP 的应用（如 Microsoft Authenticator、1Password）扫描二维码，然后输入 6 位验证码。</p>
              {setupLoading && (
                <div className="setup-loading">
                  <Spinner />
                  <span>正在生成二维码…</span>
                </div>
              )}
              {setupError && (
                <div className="form-error">
                  <span>{setupError}</span>
                  <button type="button" className="btn btn-secondary btn-sm" onClick={retrySetup}>
                    <RefreshCw size={14} /> 重试
                  </button>
                </div>
              )}
              {setup && (
                <>
                  <div className="qr-panel">
                    <img src={setup.qr_data_url} alt="TOTP 绑定二维码" width={228} height={228} />
                    <div className="qr-side">
                      <div className="qr-caption">无法扫码？手动输入密钥</div>
                      <code className="secret-box">{setup.secret}</code>
                      <CopyButton text={setup.secret} label="复制密钥" className="btn btn-secondary btn-sm" />
                      <p>验证通过后，此浏览器在 7 天内免二次验证；管理会话每次登录最多 12 小时。</p>
                    </div>
                  </div>
                  <form onSubmit={submitSetup} className="auth-form">
                    <label className="field">
                      <span>6 位验证码</span>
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
                    <button type="submit" className="btn btn-primary btn-block" disabled={busy || code.length !== 6}>
                      {busy ? <Spinner size={17} /> : <ShieldCheck size={17} />}
                      确认并开始使用
                    </button>
                  </form>
                </>
              )}
            </div>
          ) : state?.stage === "pending_totp" ? (
            <div className="auth-step">
              <div className="step-badge">STEP 2 / 2 · 二次验证</div>
              <h2>{useRecoveryCode ? "使用恢复码" : "输入验证码"}</h2>
              <p className="step-desc">
                {useRecoveryCode
                  ? "输入一个尚未使用的一次性恢复码。使用成功后，该恢复码立即失效。"
                  : "这个浏览器还没有可信记录。输入身份验证器中的 6 位验证码，或改用通行密钥；任一方式验证通过后，该浏览器 7 天内再次登录可免二次验证。"}
              </p>
              <form onSubmit={useRecoveryCode ? submitRecovery : submitTOTP} className="auth-form">
                {useRecoveryCode ? (
                  <label className="field">
                    <span>一次性恢复码</span>
                    <input
                      className="text-input code-text"
                      value={code}
                      onChange={(event) => setCode(event.target.value.toUpperCase())}
                      placeholder="ABCD-EFGH-JKLM"
                      autoComplete="off"
                      autoFocus
                    />
                  </label>
                ) : (
                  <label className="field">
                    <span>6 位验证码</span>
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
                )}
                {error && <div className="form-error">{error}</div>}
                <button
                  type="submit"
                  className="btn btn-primary btn-block"
                  disabled={busy || passkeyBusy || (useRecoveryCode ? !code.trim() : code.length !== 6)}
                >
                  {busy ? <Spinner size={17} /> : <LockKeyhole size={17} />}
                  {useRecoveryCode ? "验证恢复码" : "验证并登录"}
                </button>
              </form>
              {state?.passkey_enabled && (
                <>
                  <div className="auth-divider" role="separator">
                    <span>或使用其他方式</span>
                  </div>
                  {state.passkey_login_available ? (
                    <>
                      <button
                        type="button"
                        className="btn btn-secondary btn-block passkey-button"
                        onClick={() => void submitPasskey()}
                        disabled={busy || passkeyBusy || !canUsePasskey}
                      >
                        {passkeyBusy ? <Spinner size={17} /> : <Fingerprint size={18} />}
                        使用通行密钥验证
                      </button>
                      <div className="passkey-hint">
                        {canUsePasskey
                          ? "浏览器会要求指纹、面容、Windows Hello、PIN 或安全密钥确认。"
                          : "当前页面不是 HTTPS 安全上下文，或浏览器不支持通行密钥。请通过固定的 HTTPS 域名访问，或继续使用 TOTP / 恢复码。"}
                      </div>
                    </>
                  ) : (
                    <div className="passkey-hint">尚未添加通行密钥。请先用 TOTP 登录，再到「设置」中添加。</div>
                  )}
                  {passkeyNotice && (
                    <div className="passkey-notice" role="status">
                      {passkeyNotice}
                    </div>
                  )}
                </>
              )}
              <button
                type="button"
                className="text-link"
                onClick={() => {
                  setUseRecoveryCode((value) => !value);
                  setCode("");
                  setError("");
                  setPasskeyNotice("");
                }}
              >
                {useRecoveryCode ? "返回 TOTP 验证" : "手机不在身边？使用恢复码"}
              </button>
            </div>
          ) : (
            <div className="auth-step">
              <div className="step-badge">ADMIN ACCESS</div>
              <h2>登录控制台</h2>
              <p className="step-desc">
                仅管理员可进入。登录后，如果当前设备不在 7 天信任期内，还需要 TOTP
                {state?.passkey_login_available ? "、通行密钥" : ""}或恢复码完成二次验证。
              </p>
              <form onSubmit={submitPassword} className="auth-form">
                <label className="field">
                  <span>管理员账号</span>
                  <input
                    className="text-input"
                    value={username}
                    onChange={(event) => setUsername(event.target.value)}
                    autoComplete="username"
                    placeholder="admin"
                    required
                    autoFocus
                  />
                </label>
                <label className="field">
                  <span>密码</span>
                  <input
                    className="text-input"
                    type="password"
                    value={password}
                    onChange={(event) => setPassword(event.target.value)}
                    autoComplete="current-password"
                    placeholder="输入管理员密码"
                    required
                  />
                </label>
                {error && <div className="form-error">{error}</div>}
                <button type="submit" className="btn btn-primary btn-block" disabled={busy || passkeyBusy}>
                  {busy ? <Spinner size={17} /> : <ArrowRight size={17} />}
                  继续
                </button>
              </form>
              <div className="auth-hint">
                <Image size={15} />
                <span>首次登录会引导你绑定 TOTP 身份验证器。</span>
              </div>
            </div>
          )}
        </div>
        <p className="auth-footnote">
          <Loader2 size={13} className="spin-slow" /> 小心保管管理员密码与恢复码，它们掌握着所有上游密钥。
        </p>
      </section>
    </div>
  );
}
