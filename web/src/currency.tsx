import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { api, type PricingStatus } from "./api";

export type Currency = "CNY" | "USD";

const STORAGE_KEY = "llm-gateway.currency.v1";

interface CurrencyContextValue {
  currency: Currency;
  setCurrency: (currency: Currency) => void;
  effectiveCurrency: Currency;
  usdCnyRate: number;
  fxSource: string;
  fxSyncedAt: number;
  fxError: string;
  applyPricingStatus: (status: PricingStatus) => void;
  convert: (usd: number) => number;
  formatCost: (usd: number, exact?: boolean) => string;
  formatPerMillion: (usd: number) => string;
}

const CurrencyContext = createContext<CurrencyContextValue | null>(null);

function readStoredCurrency(): Currency {
  try {
    const value = window.localStorage.getItem(STORAGE_KEY);
    if (value === "USD") return "USD";
  } catch {
    // Ignore storage access errors and use the default CNY.
  }
  return "CNY";
}

function trimZeros(value: string): string {
  return value.includes(".") ? value.replace(/\.?0+$/, "") : value;
}

export function CurrencyProvider({ children }: { children: ReactNode }) {
  const [currency, setCurrencyState] = useState<Currency>(readStoredCurrency);
  const [usdCnyRate, setUsdCnyRate] = useState(0);
  const [fxSource, setFxSource] = useState("");
  const [fxSyncedAt, setFxSyncedAt] = useState(0);
  const [fxError, setFxError] = useState("");

  const applyPricingStatus = useCallback((status: PricingStatus) => {
    if (typeof status.usd_cny_rate === "number" && Number.isFinite(status.usd_cny_rate)) {
      setUsdCnyRate(status.usd_cny_rate);
    }
    setFxSource(status.fx_source ?? "");
    setFxSyncedAt(status.fx_synced_at ?? 0);
    setFxError(status.fx_error ?? "");
  }, []);

  useEffect(() => {
    let active = true;
    api
      .get<PricingStatus>("/api/pricing")
      .then((status) => {
        if (active) applyPricingStatus(status);
      })
      .catch(() => {
        // Pricing status is optional for pages other than the pricing panel.
      });
    return () => {
      active = false;
    };
  }, [applyPricingStatus]);

  const setCurrency = useCallback((next: Currency) => {
    setCurrencyState(next);
    try {
      window.localStorage.setItem(STORAGE_KEY, next);
    } catch {
      // Ignore storage access errors; the in-memory selection still applies.
    }
  }, []);

  const effectiveCurrency: Currency = currency === "CNY" && usdCnyRate > 0 ? "CNY" : "USD";

  const value = useMemo<CurrencyContextValue>(() => {
    const symbol = effectiveCurrency === "CNY" ? "¥" : "$";
    const convert = (usd: number) => (effectiveCurrency === "CNY" ? usd * usdCnyRate : usd);
    const formatCost = (usd: number, exact = false) => {
      const amount = convert(usd);
      if (!amount || amount <= 0) return `${symbol}0`;
      if (exact) return `${symbol}${amount.toFixed(6)}`;
      if (amount < 0.0001) return `<${symbol}0.0001`;
      if (amount < 0.01) return `${symbol}${amount.toFixed(5)}`;
      if (amount < 1) return `${symbol}${amount.toFixed(4)}`;
      return `${symbol}${amount.toFixed(2)}`;
    };
    const formatPerMillion = (usd: number) => {
      const amount = convert(usd);
      if (!amount || amount <= 0) return `${symbol}0`;
      const digits = amount < 0.01 ? 6 : 4;
      return `${symbol}${trimZeros(amount.toFixed(digits))}`;
    };
    return {
      currency,
      setCurrency,
      effectiveCurrency,
      usdCnyRate,
      fxSource,
      fxSyncedAt,
      fxError,
      applyPricingStatus,
      convert,
      formatCost,
      formatPerMillion,
    };
  }, [currency, setCurrency, effectiveCurrency, usdCnyRate, fxSource, fxSyncedAt, fxError, applyPricingStatus]);

  return <CurrencyContext.Provider value={value}>{children}</CurrencyContext.Provider>;
}

export function useCurrency(): CurrencyContextValue {
  const context = useContext(CurrencyContext);
  if (!context) throw new Error("useCurrency must be used inside CurrencyProvider");
  return context;
}
