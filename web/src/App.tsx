import { lazy, Suspense } from "react";
import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { Hexagon } from "lucide-react";
import { useAuth } from "./auth";
import { CurrencyProvider } from "./currency";
import { AuthScreen } from "./pages/AuthScreen";
import { Layout } from "./components/Layout";
import { LoadingBlock } from "./components/ui";
import { DashboardPage } from "./pages/DashboardPage";
import { LogsPage } from "./pages/LogsPage";
import { KeysPage } from "./pages/KeysPage";
import { ChannelsPage } from "./pages/ChannelsPage";
import { RoutesPage } from "./pages/RoutesPage";
import { SettingsPage } from "./pages/SettingsPage";
import { PricingPage } from "./pages/PricingPage";

// The chat page pulls in markdown rendering, so load it only when visited.
const PlaygroundPage = lazy(() =>
  import("./pages/PlaygroundPage").then((module) => ({ default: module.PlaygroundPage })),
);

export default function App() {
  const { state, loading } = useAuth();

  if (loading) {
    return (
      <div className="app-splash">
        <div className="brand-mark large"><Hexagon size={28} strokeWidth={2.3} /></div>
        <div>
          <div className="splash-title">LLM Gateway</div>
          <div className="splash-sub">正在连接控制台…</div>
        </div>
        <div className="splash-bar"><span /></div>
      </div>
    );
  }

  if (!state?.authenticated) {
    return <AuthScreen />;
  }

  return (
    <CurrencyProvider>
      <BrowserRouter>
        <Routes>
          <Route element={<Layout />}>
            <Route index element={<DashboardPage />} />
            <Route path="requests" element={<LogsPage />} />
            <Route
              path="playground"
              element={
                <Suspense
                  fallback={
                    <div className="page">
                      <LoadingBlock label="正在加载对话页…" />
                    </div>
                  }
                >
                  <PlaygroundPage />
                </Suspense>
              }
            />
            <Route path="keys" element={<KeysPage />} />
            <Route path="channels" element={<ChannelsPage />} />
            <Route path="routes" element={<RoutesPage />} />
            <Route path="pricing" element={<PricingPage />} />
            <Route path="settings" element={<SettingsPage />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Route>
        </Routes>
      </BrowserRouter>
    </CurrencyProvider>
  );
}
