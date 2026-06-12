"use client";

import React from "react";
import { Sun, Moon, Monitor } from "lucide-react";
import { useTheme, type Theme } from "@/components/theme-provider";
import { useLocale, type Locale } from "@/i18n";

export default function GeneralSettingsPage() {
  const { theme, setTheme } = useTheme();
  const { t, locale, setLocale } = useLocale();

  const choices: Array<{ value: Theme; label: string; icon: React.ComponentType<{ className?: string }> }> = [
    { value: "light", label: t("settings.general.light"), icon: Sun },
    { value: "dark", label: t("settings.general.dark"), icon: Moon },
    { value: "system", label: t("settings.general.system"), icon: Monitor },
  ];

  const langChoices: Array<{ value: Locale; label: string }> = [
    { value: "en", label: t("settings.general.languageEn") },
    { value: "zh-CN", label: t("settings.general.languageZhCN") },
  ];

  return (
    <div className="space-y-6">
      <div>
        <h3 className="text-xl font-semibold tracking-tight">{t("settings.general.title")}</h3>
        <p className="text-sm text-muted-foreground mt-1">
          {t("settings.general.subtitle")}
        </p>
      </div>

      <div className="rounded-lg border border-border bg-card p-5">
        <h4 className="font-medium mb-1">{t("settings.general.theme")}</h4>
        <p className="text-sm text-muted-foreground mb-4">
          {t("settings.general.themeSubtitle")}
        </p>
        <div className="grid grid-cols-3 gap-3 max-w-md">
          {choices.map((c) => {
            const active = theme === c.value;
            const Icon = c.icon;
            return (
              <button
                key={c.value}
                type="button"
                onClick={() => setTheme(c.value)}
                className={
                  "flex flex-col items-center gap-2 rounded-md border px-3 py-4 text-sm transition " +
                  (active
                    ? "border-primary bg-primary/10 text-primary"
                    : "border-border hover:bg-muted")
                }
              >
                <Icon className="size-5" />
                {c.label}
              </button>
            );
          })}
        </div>
      </div>

      <div className="rounded-lg border border-border bg-card p-5">
        <h4 className="font-medium mb-1">{t("settings.general.language")}</h4>
        <p className="text-sm text-muted-foreground mb-4">
          {t("settings.general.languageSubtitle")}
        </p>
        <div className="flex gap-3 flex-wrap">
          {langChoices.map((c) => {
            const active = locale === c.value;
            return (
              <button
                key={c.value}
                type="button"
                onClick={() => setLocale(c.value)}
                className={
                  "rounded-md border px-4 py-2 text-sm transition " +
                  (active
                    ? "border-primary bg-primary/10 text-primary"
                    : "border-border hover:bg-muted")
                }
              >
                {c.label}
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}
