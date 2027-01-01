import { NavLink, Outlet, useLocation } from "react-router-dom";
import {
  Clock,
  Coins,
  Hexagon,
  KeyRound,
  LayoutDashboard,
  MessageSquareText,
  ScrollText,
  Server,
  Settings,
  ShieldCheck,
  Waypoints,
} from "lucide-react";
import { useAuth } from "../auth";
import { useCurrency } from "../currency";
import { formatDateTime } from "../utils";

const navigation = [
  { to: "/", label: "总览", icon: LayoutDashboard, end: true },
  { to: "/playground", label: "对话测试", icon: MessageSquareText },
  { to: "/requests", label: "请求记录", icon: ScrollText },
  { to: "/keys", label: "API Key", icon: KeyRound },
  { to: "/channels", label: "上游", icon: Server },
  { to: "/routes", label: "模型路由", icon: Waypoints },
  { to: "/pricing", label: "模型价格", icon: Coins },
  { to: "/settings", label: "设置", icon: Settings },
];

const pageTitles: Array<[string, string]> = [
  ["/playground", "对话测试"],
  ["/requests", "请求记录"],
  ["/keys", "API Key"],
  ["/channels", "上游"],
  ["/routes", "模型路由"],
  ["/pricing", "模型价格"],
  ["/settings", "设置"],
];

function currentTitle(pathname: string): string {
  for (const [prefix, title] of pageTitles) {
    if (pathname === prefix || pathname.startsWith(`${prefix}/`)) return title;
  }
  return "总览";
}

export function Layout() {
  const { state } = useAuth();
  const { currency, setCurrency, usdCnyRate, fxSource } = useCurrency();
  const location = useLocation();
  const title = currentTitle(location.pathname);
  const username = state?.username ?? "admin";
  const version = state?.version || "dev";
  const fxTitle =
    usdCnyRate > 0
      ? `费用显示货币；当前汇率 1 USD = ¥${usdCnyRate.toFixed(4)}${fxSource ? `（${fxSource}）` : ""}`
      : "费用显示货币；汇率尚未获取，暂以美元显示";

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <div className="brand">
          <div className="brand-mark">
            <Hexagon size={22} strokeWidth={2.4} />
          </div>
          <div className="brand-copy">
            <div className="brand-name">LLM Gateway</div>
            <div className="brand-sub">private relay console</div>
            <span className="version-badge" title="当前部署版本">{version}</span>
          </div>
        </div>

        <nav className="nav" aria-label="管理后台导航">
          <div className="nav-label">工作台</div>
          {navigation.map((item) => {
            const Icon = item.icon;
            return (
              <NavLink
                key={item.to}
                to={item.to}
                end={item.end}
                className={({ isActive }) => `nav-item${isActive ? " active" : ""}`}
              >
                <Icon size={18} strokeWidth={2} aria-hidden="true" />
                <span>{item.label}</span>
              </NavLink>
            );
          })}
        </nav>

        <div className="sidebar-status">
          <div className="status-line">
            <ShieldCheck size={15} />
            <span>TOTP 保护已开启</span>
          </div>
          <div className="status-line muted">
            <Clock size={15} />
            <span>会话至 {formatDateTime(state?.session_expires_at).slice(-8)}</span>
          </div>
        </div>
      </aside>

      <div className="main-column">
        <header className="topbar">
          <div>
            <div className="topbar-kicker">CONTROL CENTER</div>
            <div className="topbar-title">{title}</div>
          </div>
          <div className="topbar-right">
            <div className="currency-toggle" role="group" aria-label="费用显示货币" title={fxTitle}>
              <button
                type="button"
                className={currency === "CNY" ? "active" : ""}
                aria-pressed={currency === "CNY"}
                onClick={() => setCurrency("CNY")}
              >
                ¥ 人民币
              </button>
              <button
                type="button"
                className={currency === "USD" ? "active" : ""}
                aria-pressed={currency === "USD"}
                onClick={() => setCurrency("USD")}
              >
                $ 美元
              </button>
            </div>
            <div className="trust-chip" title="此浏览器在 TOTP、恢复码或通行密钥验证后 7 天内可免二次验证">
              <ShieldCheck size={15} />
              <span>设备信任至 {formatDateTime(state?.trust_expires_at)}</span>
            </div>
            <div className="user-chip" title={username}>
              <span className="avatar">{username.slice(0, 1).toUpperCase()}</span>
              <span className="user-name">{username}</span>
            </div>
          </div>
        </header>
        <main className="content">
          <Outlet />
        </main>
      </div>
    </div>
  );
}
