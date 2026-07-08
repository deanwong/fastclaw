"use client";

import { useState, useEffect } from "react";
import { useRouter, usePathname } from "next/navigation";
import { getMe } from "@/lib/api";
import { apiURL, routePath } from "@/lib/base-path";
import { LoginScreen } from "./login-screen";

interface AuthGuardProps {
  children: React.ReactNode;
}

// Routes that require an admin (super_admin) role. Server APIs enforce this
// authoritatively; the client gate just stops non-admins from landing on a
// page that would render an empty / 403'd shell.
//
// /settings and /models are intentionally NOT here — settings hides
// Runtime; models merges system+user with badges. API Keys is temporarily
// UI-gated to super_admin only.
const ADMIN_PATH_PREFIXES = [
  "/admin/",
  "/providers",
  "/channels",
  "/channels-config",
  "/plugins",
  "/tools",
  "/cron",
];

function isAdminPath(pathname: string): boolean {
  return ADMIN_PATH_PREFIXES.some(
    (p) => pathname === p || pathname === p.replace(/\/$/, "") || pathname.startsWith(p + (p.endsWith("/") ? "" : "/")),
  );
}

function isOverviewPath(pathname: string): boolean {
  return pathname === "/overview" || pathname === "/overview/";
}

function isAPIKeysPath(pathname: string): boolean {
  return pathname === "/apikeys" || pathname === "/apikeys/";
}

export function AuthGuard({ children }: AuthGuardProps) {
  const router = useRouter();
  const pathname = routePath(usePathname());
  const [checked, setChecked] = useState(false);
  const [authed, setAuthed] = useState(false);

  useEffect(() => {
    let aborted = false;
    (async () => {
      // Decide between three states:
      //   - users table empty → /onboard
      //   - users exist, caller has a session → render children
      //   - users exist, caller has no session → show LoginScreen
      let configured = false;
      try {
        const res = await fetch(apiURL("/api/status"), { credentials: "same-origin" });
        if (res.ok) {
          const status = await res.json();
          configured = !!status.configured;
        }
      } catch {
        // server down — fall through to LoginScreen
      }
      if (aborted) return;

      if (!configured) {
        const onOnboard = pathname === "/onboard" || pathname.startsWith("/onboard/");
        if (!onOnboard) {
          router.replace("/onboard/");
          return;
        }
        setAuthed(true);
        setChecked(true);
        return;
      }

      // /signup is a public route when admin opens registration. Let it
      // render unauthenticated — the page itself re-checks the toggle and
      // surfaces "registration is closed" if the admin flipped it off
      // between page load and submit.
      if (pathname === "/signup" || pathname.startsWith("/signup/")) {
        setAuthed(true);
        setChecked(true);
        return;
      }

      try {
        const me = await getMe();
        if (me.ok && me.user) {
          if (
            me.user.role !== "super_admin" &&
            (isAdminPath(pathname) || isOverviewPath(pathname) || isAPIKeysPath(pathname))
          ) {
            router.replace("/agents/");
            return;
          }
          setAuthed(true);
        }
      } catch {
        // network failure — fall through to LoginScreen
      }
      if (!aborted) setChecked(true);
    })();
    return () => { aborted = true; };
  }, [router, pathname]);

  if (!checked) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <div className="h-8 w-8 animate-spin rounded-full border-2 border-muted border-t-primary" />
      </div>
    );
  }
  if (!authed) {
    return <LoginScreen onSuccess={() => setAuthed(true)} />;
  }
  return <>{children}</>;
}
