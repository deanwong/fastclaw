"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Check,
  Download,
  Info,
  Loader2,
  Search,
  Sparkles,
} from "lucide-react";
import {
  getMe,
  getAgentSkills,
  installSkill,
  searchSkills,
  type InstallSkillRequest,
  type SkillInstallScope,
  type SkillInfo,
  type SkillSearchResult,
} from "@/lib/api";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { useAgentName } from "@/hooks/use-agent-name";
import { useLocale } from "@/i18n";

const SUGGESTIONS = ["PDF", "browser", "translation", "image", "data", "automation"];
const FEATURED_QUERIES = ["PDF", "browser", "translation", "automation"];

export default function AgentSkillHubPage() {
  const agentId = useAgentIdFromURL();
  const agentName = useAgentName(agentId);
  const { t } = useLocale();
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<SkillSearchResult[]>([]);
  const [installedSkills, setInstalledSkills] = useState<SkillInfo[]>([]);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState<string | null>(null);
  const [installingId, setInstallingId] = useState<string | null>(null);
  const [installError, setInstallError] = useState<string | null>(null);
  const debounceRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [installScope, setInstallScope] = useState<SkillInstallScope>("agent");
  const [canInstallGlobal, setCanInstallGlobal] = useState(false);

  const installedNames = useMemo(
    () => new Set(installedSkills.map((skill) => skill.name)),
    [installedSkills],
  );

  const refreshInstalled = useCallback(() => {
    if (!agentId) return;
    getAgentSkills(agentId)
      .then((list) => setInstalledSkills(list || []))
      .catch(() => setInstalledSkills([]));
  }, [agentId]);

  useEffect(() => {
    refreshInstalled();
  }, [refreshInstalled]);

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

  useEffect(() => {
    if (debounceRef.current) clearTimeout(debounceRef.current);
    setInstallError(null);
    setSearchError(null);
    const trimmed = query.trim();
    setSearching(true);
    debounceRef.current = setTimeout(() => {
      const search = trimmed ? searchSkills(trimmed) : searchFeaturedSkills();
      search
        .then((items) => setResults(items.slice(0, 36)))
        .catch((err) => {
          setResults([]);
          setSearchError(err instanceof Error ? err.message : t("skillHub.searchFailed"));
        })
        .finally(() => setSearching(false));
    }, 250);
    return () => {
      if (debounceRef.current) clearTimeout(debounceRef.current);
    };
  }, [query, t]);

  const handleInstall = async (skill: SkillSearchResult) => {
    if (!agentId) return;
    setInstallError(null);
    setInstallingId(skill.id);
    try {
      const resp = await installSkill(
        buildInstallRequest(skill, agentId, installScope),
      );
      if (!resp.ok) {
        setInstallError(resp.error || t("skillHub.installFailed"));
        return;
      }
      refreshInstalled();
    } catch (err) {
      setInstallError(err instanceof Error ? err.message : t("skillHub.installFailed"));
    } finally {
      setInstallingId(null);
    }
  };

  const hasQuery = query.trim().length > 0;

  return (
    <div className="mx-auto flex max-w-6xl flex-col gap-5 p-6">
      <div className="flex flex-col gap-4">
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex min-w-0 items-center gap-3">
            <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
              <Sparkles className="h-5 w-5" />
            </div>
            <div className="min-w-0">
              <h1 className="text-2xl font-semibold tracking-tight">
                {t("skillHub.title")}
              </h1>
              <p className="text-sm text-muted-foreground">
                {t("skillHub.subtitle", { agent: agentName || agentId || "" })}
              </p>
            </div>
          </div>
          <InstallTargetSelector
            value={installScope}
            onChange={setInstallScope}
            canInstallGlobal={canInstallGlobal}
            agentName={agentName || agentId || ""}
          />
        </div>

        <div className="relative">
          <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            autoFocus
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t("skillHub.searchPlaceholder")}
            className="h-11 rounded-lg pl-9 text-base"
          />
        </div>

        <div className="flex flex-wrap gap-2">
          {SUGGESTIONS.map((item) => (
            <button
              key={item}
              type="button"
              onClick={() => setQuery(item)}
              className="rounded-full border border-border px-3 py-1.5 text-xs text-muted-foreground transition-colors hover:bg-muted/60 hover:text-foreground"
            >
              {item}
            </button>
          ))}
        </div>

      </div>

      {installError && (
        <div className="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          {installError}
        </div>
      )}

      {searchError && (
        <div className="rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">
          {t("skillHub.searchFailed")}: {searchError}
        </div>
      )}

      {searching ? (
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {Array.from({ length: 6 }).map((_, index) => (
            <Skeleton key={index} className="h-36 rounded-lg" />
          ))}
        </div>
      ) : results.length === 0 ? (
        <div className="flex min-h-[320px] flex-col items-center justify-center rounded-lg border border-border bg-card px-6 text-center">
          <Search className="mb-3 h-9 w-9 text-muted-foreground/40" />
          <p className="text-sm font-medium">
            {searchError ? t("skillHub.searchUnavailable") : t("skillHub.noResults")}
          </p>
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          <div className="flex items-center justify-between">
            <p className="text-xs font-medium uppercase tracking-wider text-muted-foreground">
              {hasQuery ? t("skillHub.results") : t("skillHub.featured")}
            </p>
            <p className="text-xs text-muted-foreground">
              {installedSkills.length} {t("skillHub.availableToAgent")}
            </p>
          </div>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {results.map((skill) => {
              const alreadyInstalled = installedNames.has(skill.skillId) || installedNames.has(skill.name);
              const busy = installingId === skill.id;
              return (
                <article
                  key={`${skill.source}-${skill.id}-${skill.version || ""}`}
                  className="flex min-h-36 flex-col rounded-lg border border-border bg-card p-4 transition-colors hover:bg-muted/40"
                >
                  <div className="flex items-start gap-3">
                    <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                      <Sparkles className="h-4 w-4" />
                    </div>
                    <div className="min-w-0 flex-1">
                      <div className="flex min-w-0 items-center gap-2">
                        <h2 className="truncate text-sm font-semibold">
                          {skill.name || skill.skillId}
                        </h2>
                        {skill.version && (
                          <Badge variant="outline" className="shrink-0 text-[10px]">
                            {skill.version}
                          </Badge>
                        )}
                      </div>
                      <p className="mt-1 line-clamp-2 text-sm text-muted-foreground">
                        {skill.description || skill.source}
                      </p>
                    </div>
                  </div>
                  <div className="mt-auto flex items-center justify-between gap-3 pt-4">
                    <span className="text-xs text-muted-foreground">
                      {skill.installs.toLocaleString()} {t("skillHub.installs")}
                    </span>
                    <div className="flex items-center gap-2">
                      <Link
                        href={buildSkillDetailHref(agentId, skill)}
                        className={buttonVariants({ size: "sm", variant: "outline" })}
                      >
                        <Info className="mr-1.5 h-3.5 w-3.5" />
                        {t("skillHub.details")}
                      </Link>
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={alreadyInstalled || busy}
                        onClick={() => handleInstall(skill)}
                      >
                        {alreadyInstalled ? (
                          <>
                            <Check className="mr-1.5 h-3.5 w-3.5" />
                            {t("skillHub.installed")}
                          </>
                        ) : busy ? (
                          <>
                            <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" />
                            {t("skillHub.installing")}
                          </>
                        ) : (
                          <>
                            <Download className="mr-1.5 h-3.5 w-3.5" />
                            {t("skillHub.install")}
                          </>
                        )}
                      </Button>
                    </div>
                  </div>
                </article>
              );
            })}
          </div>
        </div>
      )}

    </div>
  );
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
      version: skill.version,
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

function buildSkillDetailHref(agentId: string | null, skill: SkillSearchResult): string {
  if (!agentId) return "#";
  const params = new URLSearchParams();
  params.set("id", skill.id || "");
  params.set("skillId", skill.skillId || "");
  params.set("name", skill.name || "");
  params.set("source", skill.source || "");
  if (skill.version) params.set("version", skill.version);
  if (skill.description) params.set("description", skill.description);
  params.set("installs", String(skill.installs || 0));
  return `/agents/${encodeURIComponent(agentId || "")}/skillhub/detail/?${params.toString()}`;
}

async function searchFeaturedSkills(): Promise<SkillSearchResult[]> {
  const groups = await Promise.allSettled(
    FEATURED_QUERIES.map((query) => searchSkills(query)),
  );
  if (groups.every((group) => group.status === "rejected")) {
    throw groups[0].reason;
  }
  const seen = new Set<string>();
  const merged: SkillSearchResult[] = [];
  for (const group of groups) {
    if (group.status !== "fulfilled") continue;
    for (const skill of group.value) {
      const key = `${skill.source}:${skill.id || skill.skillId || skill.name}`;
      if (seen.has(key)) continue;
      seen.add(key);
      merged.push(skill);
    }
  }
  return merged.sort((a, b) => (b.installs || 0) - (a.installs || 0));
}
