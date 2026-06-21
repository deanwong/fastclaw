"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { Button, buttonVariants } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Sparkles,
  Trash2,
  Check,
  Settings,
  Download,
  Files,
  Info,
  Loader2,
  Upload,
} from "lucide-react";
import {
  getAgentSkills,
  deleteAgentSkill,
  getConfig,
  uploadSkill,
  type SkillInfo,
} from "@/lib/api";
import { ConfigureSkillDialog, type SkillEntryView } from "@/components/configure-skill-dialog";
import { CLOSE_AGENT_SETTINGS_EVENT } from "@/components/agent-settings-dialog";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { useAgentName } from "@/hooks/use-agent-name";
import { useLocale } from "@/i18n";

export default function AgentSkillsPage() {
  const agentId = useAgentIdFromURL();
  const agentName = useAgentName(agentId);
  const { t } = useLocale();
  const [skills, setSkills] = useState<SkillInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null);
  const [configureTarget, setConfigureTarget] = useState<SkillInfo | null>(null);
  const uploadInputRef = useRef<HTMLInputElement>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [uploadFile, setUploadFile] = useState<File | null>(null);
  const [uploading, setUploading] = useState(false);
  const [uploadError, setUploadError] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState(false);
  // Skill env entries are GLOBAL (keyed by skill name), so the same
  // /api/config blob feeds both the global /skills page and this
  // agent-scoped one. Lets the user configure FAL_KEY etc. from
  // whichever entry point they're already on.
  const [skillEntries, setSkillEntries] = useState<Record<string, SkillEntryView>>({});
  const fetchSkills = useCallback(() => {
    setLoading(true);
    Promise.all([
      getAgentSkills(agentId).catch(() => [] as SkillInfo[]),
      getConfig().catch(() => null),
    ])
      .then(([list, cfg]) => {
        setSkills(list || []);
        // Per-agent override map first (this page edits there); merge
        // global defaults underneath so the "configured" badge still
        // lights up when only the global value is set.
        const skillsCfg = cfg?.skills as
          | {
              entries?: Record<string, SkillEntryView>;
              agentEntries?: Record<string, Record<string, SkillEntryView>>;
            }
          | undefined;
        const globalEntries = skillsCfg?.entries || {};
        const agentMap = skillsCfg?.agentEntries?.[agentId] || {};
        const merged: Record<string, SkillEntryView> = { ...globalEntries };
        for (const [name, entry] of Object.entries(agentMap)) {
          merged[name] = entry;
        }
        setSkillEntries(merged);
      })
      .finally(() => setLoading(false));
  }, [agentId]);

  useEffect(() => {
    fetchSkills();
  }, [fetchSkills]);

  const visibleSkills = useMemo(
    () => skills.filter((skill) => skillEntries[skill.name]?.enabled !== false),
    [skills, skillEntries],
  );

  const handleDelete = async () => {
    if (!deleteTarget) return;
    await deleteAgentSkill(agentId, deleteTarget);
    setDeleteTarget(null);
    fetchSkills();
  };

  const handleUploadOpenChange = (open: boolean) => {
    setUploadOpen(open);
    if (!open) {
      setUploadFile(null);
      setUploadError(null);
      setDragOver(false);
      if (uploadInputRef.current) uploadInputRef.current.value = "";
    }
  };

  const acceptDroppedFiles = (files: FileList | null) => {
    if (!files || files.length === 0) return;
    if (files.length > 1) {
      setUploadError(t("skillHub.dropOneZip"));
      return;
    }
    const file = files[0];
    if (!/\.zip$/i.test(file.name)) {
      setUploadError(t("skillHub.zipRequired"));
      return;
    }
    setUploadFile(file);
    setUploadError(null);
  };

  const handleUploadConfirm = async () => {
    if (!uploadFile || !agentId) return;
    setUploading(true);
    setUploadError(null);
    try {
      const resp = await uploadSkill(uploadFile, agentId, undefined, "agent");
      if (!resp.ok) {
        setUploadError(resp.error || t("skillHub.uploadFailed"));
        return;
      }
      handleUploadOpenChange(false);
      fetchSkills();
    } catch (err) {
      setUploadError(err instanceof Error ? err.message : t("skillHub.uploadFailed"));
    } finally {
      setUploading(false);
      if (uploadInputRef.current) uploadInputRef.current.value = "";
    }
  };

  return (
    <div className="p-6 space-y-6 max-w-5xl mx-auto">
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-2xl font-semibold tracking-tight">{t("agent.skills.title")}</h2>
          <p className="text-sm text-muted-foreground mt-1">
            {t("agent.skills.agentPageDescription", { agent: agentName })}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Button variant="outline" onClick={() => setUploadOpen(true)}>
            <Upload className="mr-2 h-4 w-4" />
            {t("skillHub.uploadSkill")}
          </Button>
          <Link
            href={`/agents/${encodeURIComponent(agentId)}/skillhub/`}
            className={buttonVariants()}
            onClick={() => {
              window.dispatchEvent(new Event(CLOSE_AGENT_SETTINGS_EVENT));
            }}
          >
            <Download className="mr-2 h-4 w-4" />
            {t("skills.installSkill")}
          </Link>
        </div>
      </div>

      {loading ? (
        <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {[1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-40" />
          ))}
        </div>
      ) : visibleSkills.length === 0 ? (
        <div className="rounded-lg border border-border bg-card">
          <div className="flex flex-col items-center justify-center py-16">
            <div className="flex h-14 w-14 items-center justify-center rounded-2xl bg-primary/10 mb-4">
              <Sparkles className="h-7 w-7 text-primary" />
            </div>
            <p className="text-sm text-muted-foreground mb-1">
              {t("agent.skills.noAgentSkills")}
            </p>
            <p className="text-xs text-muted-foreground/60 mb-4 max-w-sm text-center">
              {t("agent.skills.noAgentSkillsDesc")}
            </p>
          </div>
        </div>
      ) : (
        <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {visibleSkills.map((skill) => (
            <div
              key={skill.name}
              className="group rounded-lg border border-border bg-card p-5 transition-colors hover:bg-muted/50"
            >
              <div className="flex items-start justify-between mb-3">
                <div className="flex items-center gap-2.5">
                  <div className="flex h-9 w-9 items-center justify-center rounded-lg bg-primary/10">
                    <Sparkles className="h-4 w-4 text-primary" />
                  </div>
                  <div>
                    <p className="text-sm font-medium">{skill.name}</p>
                    <div className="mt-1 flex flex-wrap items-center gap-1">
                      <ScopeBadge scope={skill.scope} />
                      <Badge variant="outline" className="text-[10px]">
                        {skill.type || t("agent.skills.typeFallback")}
                      </Badge>
                    </div>
                  </div>
                </div>
                <div className="flex items-center gap-0.5 opacity-0 group-hover:opacity-100 transition-opacity">
                  <Button
                    variant="ghost"
                    size="icon"
                    className="h-7 w-7 text-muted-foreground hover:text-foreground"
                    onClick={() => setConfigureTarget(skill)}
                    title={t("agent.skills.configureTooltip")}
                  >
                    <Settings className="h-3.5 w-3.5" />
                  </Button>
                  {/* Delete is agent-scope only — user-wide / global
                      skills aren't owned by this dialog; trying to
                      DELETE one through /api/agents/<id>/skills/<name>
                      would 404 (or worse, succeed silently on a
                      shadowed copy that doesn't exist). Hide the
                      button to keep the affordance honest. */}
                  {skill.scope === "agent" || skill.scope === undefined ? (
                    <Button
                      variant="ghost"
                      size="icon"
                      className="h-7 w-7 text-muted-foreground hover:text-destructive"
                      onClick={() => setDeleteTarget(skill.name)}
                      title={t("agent.skills.removeTooltip")}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  ) : null}
                </div>
              </div>
              <p className="text-sm text-muted-foreground line-clamp-2">
                {skill.description || t("agent.skills.noDescription")}
              </p>
              {isSkillEntryConfigured(skillEntries[skill.name]) && (
                <div className="mt-2 inline-flex items-center gap-1 text-[10px] text-emerald-500">
                  <Check className="h-3 w-3" />
                  {t("agent.skills.configured")}
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      <AlertDialog open={!!deleteTarget} onOpenChange={() => setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("agent.skills.removeTitle")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("agent.skills.removeDescription", {
                skill: deleteTarget || "",
                agent: agentName,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={handleDelete}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            >
              {t("agents.remove")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <ConfigureSkillDialog
        skill={configureTarget}
        agentId={agentId}
        existing={configureTarget ? skillEntries[configureTarget.name] : undefined}
        onClose={() => setConfigureTarget(null)}
        onSaved={() => {
          setConfigureTarget(null);
          fetchSkills();
        }}
      />

      <Dialog open={uploadOpen} onOpenChange={handleUploadOpenChange}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{t("agent.skills.uploadTitle")}</DialogTitle>
          </DialogHeader>

          <input
            ref={uploadInputRef}
            type="file"
            accept=".zip,application/zip,application/x-zip-compressed"
            className="hidden"
            onChange={(event) => acceptDroppedFiles(event.target.files)}
          />

          <button
            type="button"
            onClick={() => uploadInputRef.current?.click()}
            onDragOver={(event) => {
              event.preventDefault();
              setDragOver(true);
            }}
            onDragLeave={() => setDragOver(false)}
            onDrop={(event) => {
              event.preventDefault();
              setDragOver(false);
              acceptDroppedFiles(event.dataTransfer.files);
            }}
            className={`flex h-48 w-full flex-col items-center justify-center gap-3 rounded-xl border-2 border-dashed bg-muted/20 px-6 py-8 text-center transition-colors hover:bg-muted/40 ${
              dragOver ? "border-primary bg-primary/5" : "border-border"
            }`}
          >
            <Files
              className={`h-10 w-10 ${
                uploadFile ? "text-primary" : "text-muted-foreground/60"
              }`}
              strokeWidth={1.4}
            />
            {uploadFile ? (
              <div className="space-y-1">
                <p className="break-all text-sm font-medium">{uploadFile.name}</p>
                <p className="text-xs text-muted-foreground">
                  {(uploadFile.size / 1024).toFixed(1)} KB
                </p>
              </div>
            ) : (
              <p className="text-sm text-muted-foreground">
                {t("agent.skills.dragDrop")}
              </p>
            )}
          </button>

          <div className="space-y-2">
            <p className="text-sm font-medium">{t("agent.skills.fileReqs")}</p>
            <ul className="space-y-1.5 text-sm text-muted-foreground">
              <li className="flex gap-2">
                <span className="text-muted-foreground/60">•</span>
                <span>{t("skillHub.skillZipRequirement")}</span>
              </li>
              <li className="flex gap-2">
                <span className="text-muted-foreground/60">•</span>
                <span>{t("skillHub.skillManifestRequirement")}</span>
              </li>
            </ul>
          </div>

          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <Info className="h-3.5 w-3.5 shrink-0" />
            <a
              href="https://docs.claude.com/en/docs/claude-code/skills"
              target="_blank"
              rel="noreferrer"
              className="underline hover:text-foreground"
            >
              {t("skillHub.readMoreCreatingSkills")}
            </a>
          </div>

          {uploadError && (
            <p className="break-words rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">
              {uploadError}
            </p>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <Button
              variant="outline"
              onClick={() => handleUploadOpenChange(false)}
              disabled={uploading}
            >
              {t("common.cancel")}
            </Button>
            <Button
              onClick={handleUploadConfirm}
              disabled={!uploadFile || uploading}
            >
              {uploading ? (
                <>
                  <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                  {t("agent.skills.uploading")}
                </>
              ) : (
                t("agent.skills.uploadBtn")
              )}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function isSkillEntryConfigured(entry?: SkillEntryView) {
  if (!entry || entry.enabled === false) return false;
  if (entry.apiKey) return true;
  return Object.values(entry.env || {}).some((value) => value.trim() !== "");
}

// ScopeBadge surfaces which loader layer a listed skill came from so
// the user can tell at a glance whether removing it from this dialog
// will work (only agent-scope is deletable here) and whether the skill
// is shared with their other agents. Colors are deliberately distinct:
// agent (violet) reads as "mine to manage", user (amber) as "yours but
// shared", global (zinc) as "platform-managed, hands-off".
function ScopeBadge({ scope }: { scope?: SkillInfo["scope"] }) {
  const { t } = useLocale();
  if (!scope) return null;
  const label =
    scope === "agent"
      ? t("agent.skills.scopeAgent")
      : scope === "user"
        ? t("agent.skills.scopeUser")
        : t("agent.skills.scopeGlobal");
  const tone =
    scope === "agent"
      ? "border-violet-500/40 text-violet-400"
      : scope === "user"
        ? "border-blue-500/40 text-blue-400"
        : "border-zinc-500/40 text-zinc-400";
  return (
    <Badge variant="outline" className={`text-[10px] ${tone}`}>
      {label}
    </Badge>
  );
}
