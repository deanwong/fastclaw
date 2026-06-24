"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { getStatus, getMe, login as loginApi } from "@/lib/api";
import { appPath } from "@/lib/base-path";
import { logout } from "@/lib/auth";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { DotSpinner } from "@/components/ui/dot-spinner";
import { useLocale } from "@/i18n";

function landingPathForRole(role?: string) {
  return role === "super_admin" ? "/overview/" : "/agents/";
}

export default function RootPage() {
  const router = useRouter();
  const { t } = useLocale();
  const [showLogin, setShowLogin] = useState(false);
  const [loginField, setLoginField] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    getStatus()
      .then(async (status) => {
        // Never trust a stale localStorage token when the backend reports
        // the system is unconfigured — that token belongs to a previous
        // deployment and would otherwise short-circuit onboarding.
        if (!status.configured) {
          logout();
          router.replace("/onboard/");
          return;
        }
        const me = await getMe().catch(() => null);
        if (me?.ok && me.user) {
          router.replace(landingPathForRole(me.user.role));
        } else {
          setShowLogin(true);
          setLoading(false);
        }
      })
      .catch(() => {
        router.replace("/onboard/");
      });
  }, [router]);

  const handleLogin = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!loginField.trim() || !password) return;
    setError("");
    setSubmitting(true);
    try {
      const res = await loginApi(loginField.trim(), password);
      if (!res.ok) {
        setError(res.error || t("auth.invalidUsernameOrPassword"));
        return;
      }
      router.replace(landingPathForRole(res.user?.role));
    } catch {
      setError(t("auth.connectionFailed"));
    } finally {
      setSubmitting(false);
    }
  };

  if (loading && !showLogin) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <DotSpinner className="h-10 w-10 text-muted-foreground/50" />
      </div>
    );
  }

  if (showLogin) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <div className="w-full max-w-sm space-y-6 p-6">
          <div className="flex flex-col items-center gap-3">
            <img src={appPath("/logo.png")} alt="TalentsView" className="h-12 w-12" />
            <h1 className="text-xl font-bold">FastClaw</h1>
            <p className="text-sm text-muted-foreground">{t("auth.signinContinueSubtitle")}</p>
          </div>

          <form onSubmit={handleLogin} className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="login-field">{t("auth.loginFieldPlaceholder")}</Label>
              <Input
                id="login-field"
                value={loginField}
                onChange={(e) => setLoginField(e.target.value)}
                autoComplete="username"
                autoFocus
                placeholder={t("auth.usernamePlaceholderSimple")}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="login-password">{t("common.password")}</Label>
              <Input
                id="login-password"
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                autoComplete="current-password"
              />
            </div>
            {error && <p className="text-sm text-destructive">{error}</p>}
            <Button
              type="submit"
              disabled={!loginField.trim() || !password || submitting}
              className="w-full"
            >
              {submitting ? t("auth.signingIn") : t("auth.signIn")}
            </Button>
          </form>
        </div>
      </div>
    );
  }

  return null;
}
