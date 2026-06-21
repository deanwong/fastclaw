"use client";

import Link from "next/link";
import { useEffect, useMemo, useState } from "react";
import {
  ArrowLeft,
  Check,
  Download,
  ExternalLink,
  Loader2,
  Sparkles,
} from "lucide-react";
import { useSearchParams } from "next/navigation";

import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { useAgentName } from "@/hooks/use-agent-name";
import { useLocale } from "@/i18n";
import {
  getMe,
  getSkillDetail,
  installSkill,
  type InstallSkillRequest,
  type SkillInstallScope,
  type SkillSearchResult,
} from "@/lib/api";

export default function AgentSkillHubDetailPage() {
  const agentId = useAgentIdFromURL();
  const agentName = useAgentName(agentId);
  const searchParams = useSearchParams();
  const { t } = useLocale();
  const [installing, setInstalling] = useState(false);
  const [installed, setInstalled] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [loadingDetail, setLoadingDetail] = useState(true);
  const [detailError, setDetailError] = useState<string | null>(null);
  const [installScope, setInstallScope] = useState<SkillInstallScope>("agent");
  const [canInstallGlobal, setCanInstallGlobal] = useState(false);

  const initialSkill = useMemo(
    () => skillFromSearchParams(searchParams),
    [searchParams],
  );
  const [skill, setSkill] = useState<SkillSearchResult>(initialSkill);
  const sourceURL = skillSourceURL(skill);
  const canInstall = !!agentId && !!(skill.skillId || skill.id);

  useEffect(() => {
    setSkill(initialSkill);
    setLoadingDetail(true);
    setDetailError(null);
    getSkillDetail(initialSkill)
      .then((next) => setSkill({ ...initialSkill, ...next }))
      .catch((err) => {
        setDetailError(err instanceof Error ? err.message : t("skillHub.detailLoadFailed"));
      })
      .finally(() => setLoadingDetail(false));
  }, [initialSkill, t]);

  useEffect(() => {
    getMe()
      .then((me) => setCanInstallGlobal(me.user?.role === "super_admin"))
      .catch(() => setCanInstallGlobal(false));
  }, []);

  useEffect(() => {
    if (!canInstallGlobal && installScope === "global") {
      setInstallScope("agent");
    }
  }, [canInstallGlobal, installScope]);

  const handleInstall = async () => {
    if (!agentId || !canInstall) return;
    setInstalling(true);
    setError(null);
    try {
      const resp = await installSkill(
        buildInstallRequest(skill, agentId, installScope),
      );
      if (!resp.ok) {
        setError(resp.error || t("skillHub.installFailed"));
        return;
      }
      setInstalled(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("skillHub.installFailed"));
    } finally {
      setInstalling(false);
    }
  };

  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-5 p-6">
      <div className="flex items-center justify-between gap-3">
        <Link
          href={agentId ? `/agents/${agentId}/skillhub/` : "/skills/"}
          className={buttonVariants({ variant: "outline", size: "sm" })}
        >
          <ArrowLeft className="mr-1.5 h-3.5 w-3.5" />
          {t("common.back")}
        </Link>
        <Button
          variant="outline"
          disabled={!canInstall || installing || installed}
          onClick={handleInstall}
        >
          {installed ? (
            <>
              <Check className="mr-1.5 h-4 w-4" />
              {t("skillHub.installed")}
            </>
          ) : installing ? (
            <>
              <Loader2 className="mr-1.5 h-4 w-4 animate-spin" />
              {t("skillHub.installing")}
            </>
          ) : (
            <>
              <Download className="mr-1.5 h-4 w-4" />
              {t("skillHub.install")}
            </>
          )}
        </Button>
      </div>

      <section className="space-y-5 rounded-lg border border-border bg-card p-5">
        <div className="flex items-start gap-4">
          <div className="flex h-12 w-12 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
            <Sparkles className="h-5 w-5" />
          </div>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="break-words text-2xl font-semibold tracking-tight">
                {skill.name || skill.skillId || t("skillHub.details")}
              </h1>
              {skill.version && (
                <Badge variant="outline" className="shrink-0">
                  {skill.version}
                </Badge>
              )}
              {loadingDetail && (
                <Badge variant="outline" className="shrink-0">
                  {t("common.loading")}
                </Badge>
              )}
            </div>
            <p className="mt-1 text-sm text-muted-foreground">
              {t("skillHub.subtitle", { agent: agentName || agentId || "" })}
            </p>
          </div>
        </div>

        <p className="text-sm leading-6 text-muted-foreground">
          {skill.description || skill.descriptionCn || t("common.noDescription")}
        </p>

        {detailError && (
          <p className="break-words rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">
            {t("skillHub.detailLoadFailed")}: {detailError}
          </p>
        )}

        <div className="grid gap-3 rounded-lg border border-border bg-muted/20 p-3 text-sm">
          <DetailRow label={t("skillHub.detailSkillId")} value={skill.skillId || "-"} />
          <DetailRow label={t("skillHub.detailSource")} value={skill.source || "-"} />
          <DetailRow label={t("skillHub.detailVersion")} value={skill.version || skill.latestVersion || "-"} />
          <DetailRow
            label={t("skillHub.detailInstalls")}
            value={`${(skill.installs || skill.downloadCount || 0).toLocaleString()} ${t("skillHub.installs")}`}
          />
          <DetailRow label={t("skillHub.detailRegistryId")} value={skill.id || "-"} />
          {skill.ownerName || skill.owner ? (
            <DetailRow label={t("skillHub.detailOwner")} value={skill.ownerName || skill.owner || "-"} />
          ) : null}
          {skill.category ? (
            <DetailRow label={t("skillHub.detailCategory")} value={skill.category} />
          ) : null}
        </div>

        <InstallTargetSelector
          value={installScope}
          onChange={setInstallScope}
          canInstallGlobal={canInstallGlobal}
          agentName={agentName || agentId || ""}
        />

        {sourceURL && (
          <a
            href={sourceURL}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1.5 text-sm text-primary underline-offset-4 hover:underline"
          >
            {t("skillHub.openSource")}
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        )}

        {error && (
          <p className="break-words rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive">
            {error}
          </p>
        )}
      </section>
    </div>
  );
}

function DetailRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="grid grid-cols-[110px_1fr] gap-3">
      <span className="text-muted-foreground">{label}</span>
      <span className="min-w-0 break-words font-medium">{value}</span>
    </div>
  );
}

function skillFromSearchParams(searchParams: URLSearchParams): SkillSearchResult {
  return {
    id: searchParams.get("id") || "",
    skillId: searchParams.get("skillId") || "",
    name: searchParams.get("name") || "",
    source: searchParams.get("source") || "",
    version: searchParams.get("version") || undefined,
    description: searchParams.get("description") || undefined,
    installs: Number(searchParams.get("installs") || 0) || 0,
  };
}

function buildInstallRequest(
  skill: SkillSearchResult,
  agentId: string,
  scope: SkillInstallScope,
): InstallSkillRequest {
  const target =
    scope === "agent"
      ? { scope, agent: agentId }
      : { scope };
  if (skill.source === "skillhub") {
    return {
      source: "skillhub",
      name: skill.id,
      version: skill.version || skill.latestVersion,
      ...target,
    };
  }
  if (skill.source && skill.skillId) {
    return {
      source: "skills.sh",
      name: skill.id || skill.skillId,
      skillId: skill.skillId,
      repo: skill.source,
      version: skill.version,
      ...target,
    };
  }
  return {
    source: "auto",
    name: skill.skillId || skill.id,
    version: skill.version,
    ...target,
  };
}

function InstallTargetSelector({
  value,
  onChange,
  canInstallGlobal,
  agentName,
}: {
  value: SkillInstallScope;
  onChange: (scope: SkillInstallScope) => void;
  canInstallGlobal: boolean;
  agentName: string;
}) {
  const { t } = useLocale();
  const options = installTargetOptions(t, agentName, canInstallGlobal);
  const active = options.find((option) => option.value === value) || options[0];

  return (
    <div className="rounded-lg border border-border bg-muted/20 p-3">
      <div className="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
        <div className="min-w-0">
          <p className="text-sm font-medium">{t("skillHub.installTarget")}</p>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {active.description}
          </p>
        </div>
        <div className="grid grid-cols-2 gap-1 rounded-lg border border-border bg-background p-1 sm:flex">
          {options.map((option) => (
            <button
              key={option.value}
              type="button"
              onClick={() => onChange(option.value)}
              className={`rounded-md px-3 py-1.5 text-xs font-medium transition-colors ${
                value === option.value
                  ? "bg-primary text-primary-foreground shadow-sm"
                  : "text-muted-foreground hover:bg-muted hover:text-foreground"
              }`}
            >
              {option.label}
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}

function installTargetOptions(
  t: ReturnType<typeof useLocale>["t"],
  agentName: string,
  canInstallGlobal: boolean,
) {
  const options: Array<{
    value: SkillInstallScope;
    label: string;
    description: string;
  }> = [
    {
      value: "agent",
      label: t("skillHub.targetAgent"),
      description: t("skillHub.targetAgentDescription", { agent: agentName }),
    },
    {
      value: "user",
      label: t("skillHub.targetUser"),
      description: t("skillHub.targetUserDescription"),
    },
  ];
  if (canInstallGlobal) {
    options.push({
      value: "global",
      label: t("skillHub.targetGlobal"),
      description: t("skillHub.targetGlobalDescription"),
    });
  }
  return options;
}

function skillSourceURL(skill: SkillSearchResult): string {
  if (!skill.source) return "";
  if (/^https?:\/\//i.test(skill.source)) return skill.source;
  if (/^[^/\s]+\/[^/\s]+(?:\/.*)?$/.test(skill.source)) {
    const parts = skill.source.split("/");
    return `https://github.com/${parts[0]}/${parts[1]}`;
  }
  return "";
}
