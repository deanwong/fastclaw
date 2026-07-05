"use client";

import type React from "react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useSearchParams } from "next/navigation";
import {
  Check,
  Download,
  ExternalLink,
  FileUp,
  Info,
  Loader2,
  Package,
  Puzzle,
  Search,
  Settings,
  Sparkles,
  Trash2,
  Upload,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  deleteAgentSkill,
  deleteSkill,
  deleteUserSkill,
  getAgentInstalledSkills,
  getInstalledSkills,
  getSkillDetail,
  getSkillPermissionApplyUrl,
  installSkill,
  installedSkillDownloadUrl,
  searchSkills,
  uploadSkill,
  type InstalledSkillsResponse,
  type InstallSkillRequest,
  type SkillInfo,
  type SkillInstallScope,
  type SkillSearchResult,
} from "@/lib/api";
import { ConfigureSkillDialog, type SkillEntryView } from "@/components/configure-skill-dialog";
import { AgentSkillPackTab } from "@/components/skills/AgentSkillPackTab";
import { SkillPackManagerTab } from "@/components/skills/SkillPackManagerTab";
import { getConfig, getStatus } from "@/api/config";
import { useLocale } from "@/i18n";
import { cn } from "@/lib/utils";

type SkillsContext =
  | { kind: "user"; agentId?: undefined; agentName?: undefined }
  | { kind: "agent"; agentId: string; agentName?: string };

type SkillHubSearchState = {
  query: string;
  lastQuery: string;
  results: SkillSearchResult[];
  searched: boolean;
};

const EMPTY_INSTALLED: InstalledSkillsResponse = {
  skills: [],
  installedScopes: {},
  targets: [],
  permissions: {
    canInstallAgent: false,
    canInstallUser: false,
    canInstallGlobal: false,
    canUploadAgent: false,
    canUploadUser: false,
    canUploadGlobal: false,
  },
};

type SkillsTab = "installed" | "skillhub" | "packs";

export function UnifiedSkillsPage({ context }: { context: SkillsContext }) {
  const { t } = useLocale();
  const searchParams = useSearchParams();
  const initialTab: SkillsTab =
    searchParams?.get("tab") === "skillhub"
      ? "skillhub"
      : searchParams?.get("tab") === "packs"
        ? "packs"
        : "installed";
  const [tab, setTab] = useState<SkillsTab>(initialTab);
  const [isAdmin, setIsAdmin] = useState(false);
  const [installed, setInstalled] = useState<InstalledSkillsResponse>(EMPTY_INSTALLED);
  const [loadingInstalled, setLoadingInstalled] = useState(true);
  const [installedError, setInstalledError] = useState<string | null>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [configureTarget, setConfigureTarget] = useState<SkillInfo | null>(null);
  const [skillEntries, setSkillEntries] = useState<Record<string, SkillEntryView>>({});
  const [skillHubSearch, setSkillHubSearch] = useState<SkillHubSearchState>({
    query: "",
    lastQuery: "",
    results: [],
    searched: false,
  });

  const refreshInstalled = useCallback(() => {
    setLoadingInstalled(true);
    setInstalledError(null);
    const req =
      context.kind === "agent"
        ? getAgentInstalledSkills(context.agentId)
        : getInstalledSkills();
    return req
      .then((resp) => setInstalled(normalizeInstalledResponse(resp)))
      .catch((err) => {
        setInstalled(EMPTY_INSTALLED);
        setInstalledError(err instanceof Error ? err.message : t("skillHub.loadInstalledFailed"));
      })
      .finally(() => setLoadingInstalled(false));
  }, [context, t]);

  const refreshConfig = useCallback(() => {
    getConfig()
      .then((cfg) => {
        const skillsCfg = cfg?.skills as
          | {
              entries?: Record<string, SkillEntryView>;
              agentEntries?: Record<string, Record<string, SkillEntryView>>;
            }
          | undefined;
        const globalEntries = skillsCfg?.entries || {};
        if (context.kind === "agent") {
          const agentMap = skillsCfg?.agentEntries?.[context.agentId] || {};
          setSkillEntries({ ...globalEntries, ...agentMap });
        } else {
          setSkillEntries(globalEntries);
        }
      })
      .catch(() => setSkillEntries({}));
  }, [context]);

  useEffect(() => {
    // Initial page hydration must fetch both installed skills and config.
    // The callbacks also back manual refreshes after install/delete/configure.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    refreshInstalled();
    refreshConfig();
  }, [refreshInstalled, refreshConfig]);

  useEffect(() => {
    // The admin-only pack management tab only appears on the top-level
    // (user-context) skills page, so gate the isAdmin lookup on that.
    if (context.kind !== "user") return;
    getStatus()
      .then((status) => setIsAdmin(!!status?.isAdmin))
      .catch(() => setIsAdmin(false));
  }, [context.kind]);

  const showAgentPacks = context.kind === "agent";
  const showManagePacks = context.kind === "user" && isAdmin;
  const packsAvailable = showAgentPacks || showManagePacks;
  // Guard deep-links: ?tab=packs on a surface without a packs tab (e.g. a
  // regular user on /skills) would otherwise select an empty tab.
  const effectiveTab: SkillsTab = tab === "packs" && !packsAvailable ? "installed" : tab;

  const title = t("nav.skills");
  const subtitle =
    context.kind === "agent"
      ? t("skillHub.unifiedAgentSubtitle", { agent: context.agentName || context.agentId })
      : t("skillHub.unifiedUserSubtitle");

  return (
    <div className="mx-auto flex max-w-6xl flex-col gap-5 p-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="min-w-0">
          <h2 className="text-2xl font-semibold tracking-tight">{title}</h2>
          <p className="mt-1 text-sm text-muted-foreground">{subtitle}</p>
        </div>
        {/* Upload lives on the Installed tab only — Skill Hub installs from
            search results and Packs is admin-curated / agent-select, so the
            top-right upload action is irrelevant (and confusing) there. */}
        {effectiveTab === "installed" && (
          <Button onClick={() => setUploadOpen(true)} disabled={installed.targets.length === 0}>
            <Upload className="mr-2 h-4 w-4" />
            {t("skillHub.uploadSkill")}
          </Button>
        )}
      </div>

      {installedError && (
        <div className="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          {installedError}
        </div>
      )}

      <Tabs value={effectiveTab} onValueChange={(value) => value && setTab(value as SkillsTab)}>
        <TabsList>
          <TabsTrigger value="installed">
            <Puzzle className="h-4 w-4" />
            {t("skillHub.installedSkills")}
          </TabsTrigger>
          <TabsTrigger value="skillhub">
            <Sparkles className="h-4 w-4" />
            {t("skillHub.title")}
          </TabsTrigger>
          {(showAgentPacks || showManagePacks) && (
            <TabsTrigger value="packs">
              <Package className="h-4 w-4" />
              {showManagePacks
                ? t("skillPacks.manageTab")
                : t("skillPacks.selectTab")}
            </TabsTrigger>
          )}
        </TabsList>
        <TabsContent value="installed" className="mt-3">
          <InstalledSkillsTab
            context={context}
            skills={installed.skills}
            loading={loadingInstalled}
            skillEntries={skillEntries}
            onConfigure={setConfigureTarget}
            onChanged={() => {
              refreshInstalled();
              refreshConfig();
            }}
          />
        </TabsContent>
        <TabsContent value="skillhub" className="mt-3">
          <SkillHubTab
            context={context}
            installed={installed}
            loadingInstalled={loadingInstalled}
            searchState={skillHubSearch}
            onSearchStateChange={setSkillHubSearch}
            onChanged={() => {
              refreshInstalled();
              refreshConfig();
            }}
          />
        </TabsContent>
        {(showAgentPacks || showManagePacks) && (
          <TabsContent value="packs" className="mt-3">
            {showManagePacks ? (
              <SkillPackManagerTab />
            ) : showAgentPacks ? (
              <AgentSkillPackTab agentId={context.agentId} />
            ) : null}
          </TabsContent>
        )}
      </Tabs>

      <SkillUploadDialog
        open={uploadOpen}
        onOpenChange={setUploadOpen}
        context={context}
        targets={installed.targets}
        onUploaded={() => {
          setUploadOpen(false);
          refreshInstalled();
        }}
      />

      <ConfigureSkillDialog
        skill={configureTarget}
        agentId={context.kind === "agent" ? context.agentId : undefined}
        existing={configureTarget ? skillEntries[configureTarget.name] : undefined}
        onClose={() => setConfigureTarget(null)}
        onSaved={() => {
          setConfigureTarget(null);
          refreshConfig();
          refreshInstalled();
        }}
      />
    </div>
  );
}

function SkillHubTab({
  context,
  installed,
  loadingInstalled,
  searchState,
  onSearchStateChange,
  onChanged,
}: {
  context: SkillsContext;
  installed: InstalledSkillsResponse;
  loadingInstalled: boolean;
  searchState: SkillHubSearchState;
  onSearchStateChange: React.Dispatch<React.SetStateAction<SkillHubSearchState>>;
  onChanged: () => void;
}) {
  const { t } = useLocale();
  const [searching, setSearching] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [installingId, setInstallingId] = useState<string | null>(null);
  const [targetsById, setTargetsById] = useState<Record<string, SkillInstallScope>>({});
  const [detailSkill, setDetailSkill] = useState<SkillSearchResult | null>(null);
  const debounceRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const firstTarget = installed.targets[0];
  const query = searchState.query;
  const results = searchState.results;

  useEffect(() => {
    if (debounceRef.current) clearTimeout(debounceRef.current);
    setError(null);
    const trimmed = query.trim();
    if (searchState.searched && searchState.lastQuery === trimmed) {
      setSearching(false);
      return;
    }
    setSearching(true);
    debounceRef.current = setTimeout(() => {
      searchSkills(trimmed)
        .then((items) => onSearchStateChange((prev) => ({
          ...prev,
          lastQuery: trimmed,
          results: items.slice(0, 36),
          searched: true,
        })))
        .catch((err) => {
          onSearchStateChange((prev) => ({
            ...prev,
            lastQuery: trimmed,
            results: [],
            searched: true,
          }));
          setError(err instanceof Error ? err.message : t("skillHub.searchFailed"));
        })
        .finally(() => setSearching(false));
    }, 250);
    return () => {
      if (debounceRef.current) clearTimeout(debounceRef.current);
    };
  }, [query, searchState.lastQuery, searchState.searched, onSearchStateChange, t]);

  const groupedResults = groupSkillResults(results);

  const handleInstall = async (skill: SkillSearchResult) => {
    const cardID = skillCardID(skill);
    const target = targetsById[cardID] || firstTarget;
    if (!target) return;
    setInstallingId(cardID);
    setError(null);
    try {
      const resp = await installSkill(buildInstallRequest(skill, context, target));
      if (!resp.ok) {
        setError(resp.error || t("skillHub.installFailed"));
        return;
      }
      onChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("skillHub.installFailed"));
    } finally {
      setInstallingId(null);
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        <div className="relative w-full sm:max-w-md">
          <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(event) => {
              const next = event.target.value;
              onSearchStateChange((prev) => ({
                ...prev,
                query: next,
              }));
            }}
            placeholder={t("skillHub.searchPlaceholder")}
            className="pl-9"
          />
        </div>
        {loadingInstalled && (
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            {t("skillHub.loadingInstalledSkills")}
          </div>
        )}
      </div>

      {error && (
        <div className="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          {error}
        </div>
      )}

      {searching ? (
        <EmptyState icon={<Loader2 className="h-8 w-8 animate-spin" />} text={t("skillHub.searching")} />
      ) : results.length === 0 ? (
        <EmptyState icon={<Search className="h-8 w-8" />} text={searchState.searched ? t("skillHub.noResults") : t("skillHub.emptyTitle")} />
      ) : (
        <div className="flex flex-col gap-5">
          {groupedResults.map((group) => (
            <section key={group.key} className="flex flex-col gap-2">
              {group.showHeading && (
                <div className="flex items-center gap-2">
                  <h3 className="text-sm font-semibold">{group.label}</h3>
                  <Badge variant="outline" className="text-[10px] text-muted-foreground">
                    {t("skillHub.internetChannel")}
                  </Badge>
                </div>
              )}
              <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
                {group.items.map((skill) => {
                  const cardID = skillCardID(skill);
                  const scopes = installedScopesForSkill(installed.installedScopes, skill);
                  const target = targetsById[cardID] || firstTarget || "user";
                  const busy = installingId === cardID;
                  const isSkillHubViewer =
                    skill.source === "skillhub" && skill.permission?.role === "viewer";
                  const isSkillHubApplying =
                    isSkillHubViewer && skill.permissionApplicationStatus === 1;
                  return (
                    <article
                      key={cardID}
                      className="relative flex flex-col rounded-lg border border-border bg-card p-3 shadow-sm transition-colors hover:bg-muted/30 overflow-hidden"
                    >
                      {scopes.length > 0 && (
                        <div className="absolute -left-9 top-2 flex w-28 -rotate-45 items-center justify-center bg-primary py-0.5 text-center text-[10px] font-bold text-primary-foreground shadow-sm z-10">
                          {t("skillHub.installed")}
                        </div>
                      )}

                      <div className="flex items-start justify-between min-w-0">
                        <div className="flex min-w-0 flex-1 items-start gap-3">
                          <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary z-0 mt-0.5">
                            <Sparkles className="h-5 w-5" />
                          </div>
                          <div className="flex min-w-0 flex-col py-0.5">
                            <h3 className="truncate text-sm font-semibold">
                              {skill.displayName || skill.title || skill.skillName || skill.name || skill.skillId}
                            </h3>
                            <div className="mt-1 flex flex-wrap gap-1.5">
                              {scopes.length > 0 ? (
                                scopes.map((scope) => (
                                  <SkillScopeBadge key={scope} scope={scope} />
                                ))
                              ) : (
                                <Badge variant="outline" className="text-[10px] text-muted-foreground">
                                  {t("skillHub.notInstalled")}
                                </Badge>
                              )}
                            </div>
                          </div>
                        </div>
                        <Button
                          variant="ghost"
                          size="icon"
                          className="-mt-1.5 -mr-1.5 h-8 w-8 text-muted-foreground shrink-0 z-10 hover:bg-muted"
                          onClick={() => setDetailSkill(skill)}
                          title={t("skillHub.details")}
                        >
                          <Info className="h-4 w-4" />
                        </Button>
                      </div>

                      <p className="mt-3 line-clamp-2 min-h-[32px] text-xs text-muted-foreground">
                        {skill.description || skill.descriptionCn || t("common.noDescription")}
                      </p>

                      <div className="mt-auto flex items-center gap-1.5 pt-3">
                        {isSkillHubApplying ? (
                          <span className="inline-flex h-8 items-center rounded-md bg-muted/30 px-2.5 text-[10px] font-medium text-muted-foreground">
                            申请中
                          </span>
                        ) : isSkillHubViewer ? (
                          <Button
                            variant="ghost"
                            className="shrink-0 h-8 px-2.5 text-[10px] bg-muted/30 hover:bg-muted"
                            onClick={async () => {
                              const url = await getSkillPermissionApplyUrl({
                                skillId: skill.skillId || skill.id,
                                name: skill.name,
                              });
                              if (url) {
                                window.open(url, "_blank", "noreferrer");
                              }
                            }}
                          >
                            <ExternalLink className="mr-1.5 h-3.5 w-3.5" />
                            申请权限
                          </Button>
                        ) : (
                          <Button
                            variant="ghost"
                            className="shrink-0 h-8 px-2.5 text-[10px] bg-muted/30 hover:bg-muted"
                            onClick={() => handleInstall(skill)}
                            disabled={busy || installed.targets.length === 0}
                          >
                            {busy ? <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" /> : <Download className="mr-1.5 h-3.5 w-3.5" />}
                            {t("skillHub.installTo")}
                          </Button>
                        )}
                        {!isSkillHubViewer && (
                          <SkillTargetTabs
                            targets={installed.targets}
                            value={target}
                            onValueChange={(next) =>
                              setTargetsById((prev) => ({ ...prev, [cardID]: next }))
                            }
                          />
                        )}
                      </div>
                    </article>
                  );
                })}
              </div>
            </section>
          ))}
        </div>
      )}

      <SkillDetailDialog skill={detailSkill} onOpenChange={(open) => !open && setDetailSkill(null)} />
    </div>
  );
}

function InstalledSkillsTab({
  context,
  skills,
  loading,
  skillEntries,
  onConfigure,
  onChanged,
}: {
  context: SkillsContext;
  skills: SkillInfo[];
  loading: boolean;
  skillEntries: Record<string, SkillEntryView>;
  onConfigure: (skill: SkillInfo) => void;
  onChanged: () => void;
}) {
  const { t } = useLocale();
  const [deleting, setDeleting] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [detailSkill, setDetailSkill] = useState<SkillSearchResult | null>(null);

  const handleDelete = async (skill: SkillInfo) => {
    setDeleting(skill.name);
    setError(null);
    try {
      if (skill.scope === "agent") {
        if (context.kind !== "agent") return;
        await deleteAgentSkill(context.agentId, skill.name);
      } else if (skill.scope === "user") {
        await deleteUserSkill(skill.name);
      } else if (skill.scope === "global") {
        await deleteSkill(skill.name);
      }
      onChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("skillHub.deleteFailed"));
    } finally {
      setDeleting(null);
    }
  };

  if (loading) {
    return <EmptyState icon={<Loader2 className="h-8 w-8 animate-spin" />} text={t("skillHub.loadingInstalledSkills")} />;
  }

  return (
    <div className="flex flex-col gap-4">
      {error && (
        <div className="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          {error}
        </div>
      )}
      {skills.length === 0 ? (
        <EmptyState icon={<Puzzle className="h-8 w-8" />} text={t("skillHub.noInstalledSkills")} />
      ) : (
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {skills.map((skill) => (
            <article
              key={`${skill.scope}-${skill.name}`}
              className="group flex min-h-36 flex-col rounded-lg border border-border bg-card p-4 shadow-sm transition-colors hover:bg-muted/30"
            >
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <div className="flex min-w-0 items-center gap-2">
                    <Puzzle className="h-4 w-4 shrink-0 text-muted-foreground" />
                    <h3 className="truncate text-sm font-semibold">{skill.name}</h3>
                  </div>
                  <div className="mt-2 flex flex-wrap gap-1.5">
                    <SkillScopeBadge scope={skill.scope || "global"} />
                    {(skill.installedScopes || []).filter((scope) => scope !== skill.scope).map((scope) => (
                      <SkillScopeBadge key={scope} scope={scope} muted />
                    ))}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100">
                  <Button
                    variant="ghost"
                    size="icon"
                    className="h-8 w-8 text-muted-foreground hover:text-foreground"
                    title={t("skillHub.details")}
                    onClick={() => setDetailSkill({
                      id: skill.name,
                      skillId: skill.name,
                      name: skill.name,
                      source: "local",
                      installs: 0,
                      description: skill.description,
                      displayName: skill.name,
                    })}
                  >
                    <Info className="h-4 w-4" />
                  </Button>
                  {skill.canConfigure && (
                    <Button
                      variant="ghost"
                      size="icon"
                      className="h-8 w-8 text-muted-foreground hover:text-foreground"
                      title={t("skillHub.configureTooltip")}
                      onClick={() => onConfigure(skill)}
                    >
                      <Settings className="h-4 w-4" />
                    </Button>
                  )}
                  {canDownloadInstalledSkill(skill) && (
                    <a
                      className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                      title={t("skillHub.downloadZip")}
                      href={installedSkillDownloadUrl(
                        skill,
                        context.kind === "agent" ? context.agentId : undefined,
                      )}
                      download={`${skill.name}.zip`}
                    >
                      <Download className="h-4 w-4" />
                    </a>
                  )}
                  {skill.canDelete && (
                    <Button
                      variant="ghost"
                      size="icon"
                      className="h-8 w-8 text-muted-foreground hover:text-destructive"
                      title={t("skillHub.removeTooltip")}
                      onClick={() => handleDelete(skill)}
                      disabled={deleting === skill.name}
                    >
                      {deleting === skill.name ? <Loader2 className="h-4 w-4 animate-spin" /> : <Trash2 className="h-4 w-4" />}
                    </Button>
                  )}
                </div>
              </div>
              <p className="mt-3 line-clamp-2 min-h-[40px] text-sm text-muted-foreground">
                {skill.description || t("common.noDescription")}
              </p>
              {isSkillEntryConfigured(skillEntries[skill.name]) && (
                <div className="mt-3 inline-flex items-center gap-1 text-[10px] text-emerald-500">
                  <Check className="h-3 w-3" />
                  {t("common.configured")}
                </div>
              )}
            </article>
          ))}
        </div>
      )}

      <SkillDetailDialog skill={detailSkill} onOpenChange={(open) => !open && setDetailSkill(null)} />
    </div>
  );
}

function SkillUploadDialog({
  open,
  onOpenChange,
  context,
  targets,
  onUploaded,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  context: SkillsContext;
  targets: SkillInstallScope[];
  onUploaded: () => void;
}) {
  const { t } = useLocale();
  const inputRef = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<File | null>(null);
  const [target, setTarget] = useState<SkillInstallScope>(targets[0] || "user");
  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setTarget(targets[0] || "user");
      setFile(null);
      setError(null);
    }
  }, [open, targets]);

  const handleUpload = async () => {
    if (!file || !target) return;
    setUploading(true);
    setError(null);
    try {
      const resp = await uploadSkill(
        file,
        context.kind === "agent" ? context.agentId : undefined,
        undefined,
        target,
      );
      if (!resp.ok) {
        setError(resp.error || t("skillHub.uploadFailed"));
        return;
      }
      onUploaded();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("skillHub.uploadFailed"));
    } finally {
      setUploading(false);
      if (inputRef.current) inputRef.current.value = "";
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("skillHub.uploadSkill")}</DialogTitle>
          <DialogDescription>
            {t("skillHub.uploadDescription")}
          </DialogDescription>
        </DialogHeader>

        <input
          ref={inputRef}
          type="file"
          accept=".zip,application/zip,application/x-zip-compressed"
          className="hidden"
          onChange={(event) => {
            const next = event.target.files?.[0] || null;
            if (next && !/\.zip$/i.test(next.name)) {
              setError(t("skillHub.zipRequired"));
              setFile(null);
              return;
            }
            setError(null);
            setFile(next);
          }}
        />

        <div className="space-y-4">
          <button
            type="button"
            onClick={() => inputRef.current?.click()}
            className="flex w-full flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-border bg-muted/20 px-4 py-8 text-center transition-colors hover:bg-muted/40"
          >
            <FileUp className="h-8 w-8 text-muted-foreground" />
            <span className="text-sm font-medium">
              {file ? file.name : t("skillHub.chooseSkillZip")}
            </span>
            <span className="text-xs text-muted-foreground">{t("skillHub.skillRootRequirement")}</span>
          </button>

          <div className="flex flex-col gap-1.5">
            <div className="flex items-center gap-2">
              <Label className="text-xs">{t("skillHub.installTarget")}</Label>
              <SkillTargetTabs targets={targets} value={target} onValueChange={setTarget} />
            </div>
            <p className="text-[11px] text-muted-foreground">{scopeDescription(target, t)}</p>
          </div>

          {error && <p className="text-sm text-destructive">{error}</p>}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t("common.cancel")}
          </Button>
          <Button onClick={handleUpload} disabled={!file || !target || uploading}>
            {uploading ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Upload className="mr-2 h-4 w-4" />}
            {t("common.upload")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function SkillTargetTabs({
  targets,
  value,
  onValueChange,
  className,
}: {
  targets: SkillInstallScope[];
  value: SkillInstallScope;
  onValueChange: (target: SkillInstallScope) => void;
  className?: string;
}) {
  const { t } = useLocale();
  if (targets.length === 0) {
    return (
      <div className={cn("inline-flex h-8 items-center justify-center rounded-md bg-muted px-2.5 text-[10px] text-muted-foreground", className)}>
        {t("skillHub.noTarget")}
      </div>
    );
  }
  return (
    <div className={cn("inline-flex h-8 items-center justify-center rounded-md bg-muted p-1 text-muted-foreground", className)}>
      {targets.map((scope) => (
        <button
          key={scope}
          type="button"
          onClick={() => onValueChange(scope)}
          className={cn(
            "inline-flex items-center justify-center whitespace-nowrap rounded-[4px] px-2.5 py-1 text-[10px] font-medium transition-all focus-visible:outline-none disabled:pointer-events-none disabled:opacity-50",
            value === scope
              ? "bg-background text-foreground shadow-sm"
              : "hover:text-foreground",
          )}
        >
          {scopeLabel(scope, t)}
        </button>
      ))}
    </div>
  );
}

export function SkillScopeBadge({
  scope,
  muted,
}: {
  scope: SkillInstallScope | string;
  muted?: boolean;
}) {
  const { t } = useLocale();
  return (
    <Badge
      variant="outline"
      className={cn(
        "text-[10px]",
        muted
          ? "text-muted-foreground"
          : scope === "agent"
            ? "border-primary/20 bg-primary/10 text-primary hover:bg-primary/20"
            : scope === "global"
              ? "border-emerald-500/20 bg-emerald-500/10 text-emerald-600 hover:bg-emerald-500/20"
              : "border-blue-500/20 bg-blue-500/10 text-blue-600 hover:bg-blue-500/20"
      )}
    >
      {scopeLabel(scope, t)}
    </Badge>
  );
}

function EmptyState({ icon, text }: { icon: React.ReactNode; text: string }) {
  return (
    <div className="flex min-h-64 flex-col items-center justify-center rounded-lg border border-border bg-card px-6 text-center text-muted-foreground">
      {icon}
      <p className="mt-3 text-sm font-medium">{text}</p>
    </div>
  );
}

function normalizeInstalledResponse(resp: InstalledSkillsResponse): InstalledSkillsResponse {
  return {
    skills: resp?.skills || [],
    installedScopes: resp?.installedScopes || {},
    targets: resp?.targets || [],
    permissions: resp?.permissions || EMPTY_INSTALLED.permissions,
  };
}

function installedScopesForSkill(
  installedScopes: Record<string, SkillInstallScope[]>,
  skill: SkillSearchResult,
): SkillInstallScope[] {
  const keys = [skill.installName, skill.skillName, skill.id, skill.skillId, skill.name, skill.displayName].filter(Boolean) as string[];
  for (const key of keys) {
    if (installedScopes[key]?.length) return installedScopes[key];
  }
  return [];
}

function buildInstallRequest(
  skill: SkillSearchResult,
  context: SkillsContext,
  scope: SkillInstallScope,
): InstallSkillRequest {
  if (skill.source === "skillhub") {
    return {
      source: "skillhub",
      name: skill.installName || skill.skillName || skill.id || skill.skillId,
      skillId: skill.skillId,
      version: skill.version || skill.latestVersion,
      scope,
      agent: context.kind === "agent" ? context.agentId : undefined,
    };
  }
  return {
    source: "skills.sh",
    name: skill.installName || skill.skillId || skill.id || skill.name,
    skillId: skill.skillId,
    repo: skill.source,
    version: skill.version || skill.latestVersion,
    scope,
    agent: context.kind === "agent" ? context.agentId : undefined,
  };
}

function skillCardID(skill: SkillSearchResult): string {
  return `${skill.source || "skill"}:${skill.id || skill.skillId || skill.name || skill.displayName || ""}:${skill.version || skill.latestVersion || ""}`;
}

function groupSkillResults(results: SkillSearchResult[]): Array<{
  key: string;
  label: string;
  showHeading: boolean;
  items: SkillSearchResult[];
}> {
  const groups = new Map<string, { key: string; label: string; showHeading: boolean; items: SkillSearchResult[] }>();
  const hasInternet = results.some(isInternetSkill);
  for (const skill of results) {
    const isInternet = isInternetSkill(skill);
    const label = isInternet ? internetChannelLabel(skill) : "SkillHub";
    const key = isInternet ? `internet:${label}` : "skillhub";
    const existing = groups.get(key);
    if (existing) {
      existing.items.push(skill);
      continue;
    }
    groups.set(key, {
      key,
      label,
      showHeading: isInternet && hasInternet,
      items: [skill],
    });
  }
  return Array.from(groups.values());
}

function isInternetSkill(skill: SkillSearchResult): boolean {
  return skill.registry === "internet" || (skill.source !== "skillhub" && skill.channel !== "skillhub");
}

function internetChannelLabel(skill: SkillSearchResult): string {
  return skill.channel || skill.source || "Internet";
}

function SkillDetailDialog({
  skill,
  onOpenChange,
}: {
  skill: SkillSearchResult | null;
  onOpenChange: (open: boolean) => void;
}) {
  const { t, formatNumber } = useLocale();
  const detailKey = skill ? skillCardID(skill) : "";
  const [detail, setDetail] = useState<{
    key: string;
    skill?: SkillSearchResult;
    error?: string;
  }>({ key: "" });
  const display = detail.key === detailKey && detail.skill ? detail.skill : skill;
  const localDetail = !!skill && isLocalInstalledSkill(skill);
  const loading = !!skill && !localDetail && detail.key !== detailKey;
  const error = detail.key === detailKey ? detail.error : undefined;
  const sourceURL = display ? skillSourceURL(display) : "";

  useEffect(() => {
    if (!skill) return;
    if (isLocalInstalledSkill(skill)) {
      return;
    }
    let cancelled = false;
    getSkillDetail(skill)
      .then((next) => {
        if (!cancelled) {
          setDetail({ key: detailKey, skill: { ...skill, ...next } });
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setDetail({
            key: detailKey,
            error: err instanceof Error ? err.message : t("skillHub.detailLoadFailed"),
          });
        }
      });
    return () => {
      cancelled = true;
    };
  }, [detailKey, skill, t]);

  return (
    <Dialog open={!!skill} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="break-words">
            {display?.displayName || display?.skillName || display?.name || display?.skillId || t("skillHub.details")}
          </DialogTitle>
          <DialogDescription>
            {display?.description || display?.descriptionCn || t("common.noDescription")}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          {loading && (
            <div className="inline-flex items-center gap-2 text-xs text-muted-foreground">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              {t("common.loading")}
            </div>
          )}
          {error && (
            <p className="break-words rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">
              {error}
            </p>
          )}
          <div className="grid gap-3 rounded-lg border border-border bg-muted/20 p-3 text-sm">
            <DetailRow label={t("skillHub.detailSkillId")} value={display?.skillId || "-"} />
            <DetailRow label={t("skillHub.detailSource")} value={display?.source || "-"} />
            <DetailRow label={t("skillHub.detailVersion")} value={display?.version || display?.latestVersion || "-"} />
            <DetailRow
              label={t("skillHub.detailInstalls")}
              value={`${formatNumber(display?.installs || display?.downloadCount || 0)} ${t("skillHub.installs")}`}
            />
            <DetailRow label={t("skillHub.detailRegistryId")} value={display?.id || "-"} />
            {display?.ownerName || display?.owner ? (
              <DetailRow label={t("skillHub.detailOwner")} value={display.ownerName || display.owner || "-"} />
            ) : null}
            {display?.category ? (
              <DetailRow label={t("skillHub.detailCategory")} value={display.category} />
            ) : null}
          </div>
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
        </div>
      </DialogContent>
    </Dialog>
  );
}

function DetailRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="grid grid-cols-[120px_1fr] gap-3">
      <span className="text-muted-foreground">{label}</span>
      <span className="min-w-0 break-words font-medium">{value}</span>
    </div>
  );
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

function isLocalInstalledSkill(skill: SkillSearchResult): boolean {
  const source = (skill.source || "").trim();
  return source === "" || source === "local" || source.startsWith("/") || source.includes("\\");
}

function scopeLabel(
  scope: SkillInstallScope | string,
  t: (key: string, vars?: Record<string, string | number>) => string,
): string {
  switch (scope) {
    case "agent":
      return t("skillHub.targetAgent");
    case "user":
      return t("skillHub.mySkills");
    case "global":
      return t("skillHub.targetGlobal");
    default:
      return String(scope || t("skillHub.typeFallback"));
  }
}

function scopeDescription(
  scope: SkillInstallScope,
  t: (key: string, vars?: Record<string, string | number>) => string,
): string {
  switch (scope) {
    case "agent":
      return t("skillHub.targetAgentDescription", { agent: t("common.agent") });
    case "global":
      return t("skillHub.targetGlobalDescription");
    case "user":
    default:
      return t("skillHub.targetUserDescription");
  }
}

function isSkillEntryConfigured(entry?: SkillEntryView) {
  if (!entry || entry.enabled === false) return false;
  if (entry.apiKey && !entry.apiKey.includes("****")) return true;
  if (entry.apiKey && entry.apiKey.includes("****")) return true;
  if (entry.env && Object.values(entry.env).some((value) => value !== "")) return true;
  return false;
}

function canDownloadInstalledSkill(skill: SkillInfo): boolean {
  return skill.actions?.download ?? skill.canConfigure ?? skill.canDelete ?? false;
}
