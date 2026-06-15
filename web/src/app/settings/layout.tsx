"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useSettingsAccess } from "@/components/settings-access";
import { useLocale } from "@/i18n";
import { routePath } from "@/lib/base-path";

export default function SettingsLayout({ children }: { children: React.ReactNode }) {
  const pathname = routePath(usePathname());
  const { t } = useLocale();
  const { isSuperAdmin, showAccountSettings } = useSettingsAccess();

  const items = [
    { href: "/settings/general", label: t("settings.general.title"), adminOnly: false },
    { href: "/settings/account", label: t("settings.account.title"), adminOnly: false },
    { href: "/settings/about", label: t("settings.about.title"), adminOnly: false },
    { href: "/settings/runtime", label: t("settings.runtime.title"), adminOnly: true },
  ];
  const visible = items.filter((i) => {
    if (!showAccountSettings && i.href === "/settings/account") {
      return false;
    }
    return !i.adminOnly || isSuperAdmin;
  });

  return (
    <div className="flex flex-col md:flex-row md:gap-8 p-4 md:p-6 max-w-6xl mx-auto md:min-h-[calc(100vh-3.5rem)]">
      <aside className="md:w-48 md:shrink-0 mb-4 md:mb-0">
        <h2 className="text-lg font-semibold tracking-tight mb-3 md:mb-4">{t("settings.title")}</h2>
        {/* Horizontal scroll-tabs on mobile, vertical list on desktop. */}
        <nav className="flex flex-row md:flex-col gap-1 overflow-x-auto md:overflow-visible -mx-1 px-1 md:mx-0 md:px-0">
          {visible.map((it) => {
            const active = pathname === it.href || pathname.startsWith(it.href + "/");
            return (
              <Link
                key={it.href}
                href={it.href}
                className={
                  "shrink-0 md:shrink-0 whitespace-nowrap rounded-md px-3 py-2 text-sm transition " +
                  (active
                    ? "bg-accent text-accent-foreground"
                    : "text-muted-foreground hover:bg-muted hover:text-foreground")
                }
              >
                {it.label}
              </Link>
            );
          })}
        </nav>
      </aside>
      <div className="flex-1 min-w-0">{children}</div>
    </div>
  );
}
