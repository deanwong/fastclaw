"use client";

import React, { createContext, useContext, useState, useCallback, useEffect } from "react";
import { en } from "./locales/en";
import { zhCN } from "./locales/zh-CN";

export type Locale = "en" | "zh-CN";

const allMessages = {
  en,
  "zh-CN": zhCN,
} as const;

const STORAGE_KEY = "fastclaw-locale";
const COOKIE_NAME = "fastclaw-locale";

function isLocale(v: string): v is Locale {
  return v === "en" || v === "zh-CN";
}

function detectBrowserLocale(): Locale {
  if (typeof navigator === "undefined") return "en";
  const lang = navigator.language || (navigator.languages as string[] | undefined)?.[0] || "";
  if (lang.startsWith("zh")) return "zh-CN";
  return "en";
}

function readStoredLocale(): Locale | null {
  if (typeof window === "undefined") return null;
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    if (v && isLocale(v)) return v;
  } catch {
    // ignore
  }
  return null;
}

function persistLocale(l: Locale) {
  if (typeof window === "undefined") return;
  try {
    localStorage.setItem(STORAGE_KEY, l);
  } catch {
    // ignore
  }
  const maxAge = 60 * 60 * 24 * 365;
  document.cookie = `${COOKIE_NAME}=${l};path=/;max-age=${maxAge};SameSite=Lax`;
}

type NestedMessages = typeof en;

function getByPath(obj: Record<string, unknown>, path: string): string | undefined {
  const keys = path.split(".");
  let cur: unknown = obj;
  for (const k of keys) {
    if (cur == null || typeof cur !== "object") return undefined;
    cur = (cur as Record<string, unknown>)[k];
  }
  return typeof cur === "string" ? cur : undefined;
}

interface LocaleContextValue {
  locale: Locale;
  setLocale: (l: Locale) => void;
  t: (key: string, vars?: Record<string, string | number>) => string;
  formatTime: (d: Date | string | number) => string;
  formatDate: (d: Date | string | number) => string;
  formatDateTime: (d: Date | string | number) => string;
  formatNumber: (n: number) => string;
}

const LocaleContext = createContext<LocaleContextValue | null>(null);

export function LocaleProvider({ children }: { children: React.ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(() => {
    return readStoredLocale() ?? detectBrowserLocale();
  });

  // Keep html[lang] in sync after every locale change.
  useEffect(() => {
    document.documentElement.lang = locale;
  }, [locale]);

  const setLocale = useCallback((l: Locale) => {
    setLocaleState(l);
    persistLocale(l);
  }, []);

  const messages = allMessages[locale] as unknown as Record<string, unknown>;

  const t = useCallback(
    (key: string, vars?: Record<string, string | number>): string => {
      const msg = getByPath(messages, key);
      if (msg == null) {
        // Fallback: return last segment of key so UI degrades gracefully.
        return key.split(".").pop() ?? key;
      }
      if (!vars) return msg;
      return msg.replace(/\{(\w+)\}/g, (_, k) => String(vars[k] ?? `{${k}}`));
    },
    [messages],
  );

  const formatTime = useCallback(
    (d: Date | string | number): string => {
      const date = d instanceof Date ? d : new Date(d);
      return date.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" });
    },
    [locale],
  );

  const formatDate = useCallback(
    (d: Date | string | number): string => {
      const date = d instanceof Date ? d : new Date(d);
      return date.toLocaleDateString(locale, { month: "short", day: "numeric" });
    },
    [locale],
  );

  const formatDateTime = useCallback(
    (d: Date | string | number): string => {
      const date = d instanceof Date ? d : new Date(d);
      return date.toLocaleString(locale);
    },
    [locale],
  );

  const formatNumber = useCallback(
    (n: number): string => {
      return n.toLocaleString(locale);
    },
    [locale],
  );

  return (
    <LocaleContext.Provider
      value={{ locale, setLocale, t, formatTime, formatDate, formatDateTime, formatNumber }}
    >
      {children}
    </LocaleContext.Provider>
  );
}

export function useLocale() {
  const ctx = useContext(LocaleContext);
  if (!ctx) throw new Error("useLocale must be used within LocaleProvider");
  return ctx;
}

// Re-export message type for typed usage elsewhere.
export type { NestedMessages };
