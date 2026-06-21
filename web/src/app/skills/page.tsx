"use client";

import { useEffect, useMemo, useRef, useState } from "react";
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
import { DotSpinner } from "@/components/ui/dot-spinner";
import { Sparkles, Trash2, Download, Loader2, Check, Settings, Upload, Files, Info } from "lucide-react";
import {
  getSkills,
  getUserSkills,
  deleteSkill,
  deleteUserSkill,
  uploadSkill,
  getConfig,
  getMe,
  type SkillInfo,
  type SkillInstallScope,
} from "@/lib/api";
import { ConfigureSkillDialog, type SkillEntryView } from "@/components/configure-skill-dialog";
import { useLocale } from "@/i18n";

export default function SkillsPage() {
  const { t } = useLocale();
  const [skills, setSkills] = useState<SkillInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [deleteTarget, setDeleteTarget] = useState<SkillInfo | null>(null);
  const [configureTarget, setConfigureTarget] = useState<SkillInfo | null>(null);
  const [isAdmin, setIsAdmin] = useState(false);
  // Per-skill saved entries (apiKey/env values come back masked from
  // GET /api/config — the dialog renders them as placeholders so the
  // user can tell something is configured, and POST preserves any field
  // that's still masked on save).
  const [skillEntries, setSkillEntries] = useState<Record<string, SkillEntryView>>({});
  // Upload-zip state. Backend route is the same as the agent-scoped
  // upload but without the ?agent= query param — it lands in the global
  // ~/.fastclaw/skills dir, which the resolveInstallTarget handler
  // gates behind admin (this page is already admin-only).
  const uploadInputRef = useRef<HTMLInputElement>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [uploadFile, setUploadFile] = useState<File | null>(null);
  const [uploading, setUploading] = useState(false);
  const [uploadError, setUploadError] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState(false);

  const fetchSkills = () => {
    setLoading(true);
    Promise.all([
      getUserSkills().catch(() => [] as SkillInfo[]),
      getSkills().catch(() => [] as SkillInfo[]),
      getConfig().catch(() => null),
      getMe().catch(() => null),
    ])
      .then(([userList, globalList, cfg, me]) => {
        setIsAdmin(me?.user?.role === "super_admin");
        setSkills([
          ...(userList || []).map((skill) => ({ ...skill, scope: "user" as const })),
          ...(globalList || []).map((skill) => ({ ...skill, scope: "global" as const })),
        ]);
        const entries =
          (cfg?.skills as { entries?: Record<string, SkillEntryView> } | undefined)?.entries || {};
        setSkillEntries(entries);
      })
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    fetchSkills();
  }, []);

  const visibleSkills = useMemo(
    () => skills.filter((skill) => skillEntries[skill.name]?.enabled !== false),
    [skills, skillEntries],
  );

  const handleDelete = async () => {
    if (!deleteTarget) return;
    if (deleteTarget.scope === "global") {
      await deleteSkill(deleteTarget.name);
    } else {
      await deleteUserSkill(deleteTarget.name);
    }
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
      setUploadError("Please drop only one .zip file at a time.");
      return;
    }
    const f = files[0];
    if (!/\.zip$/i.test(f.name)) {
      setUploadError("File must be a .zip archive.");
      return;
    }
    setUploadFile(f);
    setUploadError(null);
  };

  const handleUploadConfirm = async () => {
    if (!uploadFile) return;
    setUploading(true);
    setUploadError(null);
    try {
      const scope: SkillInstallScope = isAdmin ? "global" : "user";
      const resp = await uploadSkill(uploadFile, undefined, undefined, scope);
      if (!resp.ok) {
        setUploadError(resp.error || "upload failed");
        return;
      }
      setUploadOpen(false);
      setUploadFile(null);
      fetchSkills();
    } catch (e) {
      setUploadError(e instanceof Error ? e.message : "upload failed");
    } finally {
      setUploading(false);
      if (uploadInputRef.current) uploadInputRef.current.value = "";
    }
  };

  return (
    <div className="p-6 space-y-6 max-w-5xl mx-auto">
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-2xl font-semibold tracking-tight">{t("skills.title")}</h2>
          <p className="text-sm text-muted-foreground mt-1">
            {t("skills.subtitle")}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" onClick={() => setUploadOpen(true)}>
            <Upload className="h-4 w-4 mr-2" />
            {t("skills.uploadSkills")}
          </Button>
          <Link href="/skillhub/" className={buttonVariants()}>
            <Download className="h-4 w-4 mr-2" />
            {t("skills.installSkill")}
          </Link>
        </div>
      </div>

      {loading ? (
        <div className="flex px-12 py-16 items-center justify-center">
          <DotSpinner className="h-10 w-10 text-muted-foreground/50" />
        </div>
      ) : visibleSkills.length === 0 ? (
        <div className="rounded-lg border border-border bg-card">
          <div className="flex flex-col items-center justify-center py-16">
            <div className="flex h-14 w-14 items-center justify-center rounded-2xl bg-primary/10 mb-4">
              <Sparkles className="h-7 w-7 text-primary" />
            </div>
            <p className="text-sm text-muted-foreground mb-1">{t("skills.noSkills")}</p>
            <p className="text-xs text-muted-foreground/60">
              {t("skills.noSkillsSubtitle")}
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
                        {skill.type || "skill"}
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
                    title="Configure env / API keys"
                  >
                    <Settings className="h-3.5 w-3.5" />
                  </Button>
                  {skill.scope !== "global" || isAdmin ? (
                    <Button
                      variant="ghost"
                      size="icon"
                      className="h-7 w-7 text-muted-foreground hover:text-destructive"
                      onClick={() => setDeleteTarget(skill)}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  ) : null}
                </div>
              </div>
              <p className="text-sm text-muted-foreground line-clamp-2">
                {skill.description || t("skills.noDescription")}
              </p>
              {isSkillEntryConfigured(skillEntries[skill.name]) && (
                <div className="mt-2 inline-flex items-center gap-1 text-[10px] text-emerald-500">
                  <Check className="h-3 w-3" />
                  {t("skills.configured")}
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      <Dialog open={uploadOpen} onOpenChange={handleUploadOpenChange}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Upload skill</DialogTitle>
          </DialogHeader>

          <input
            ref={uploadInputRef}
            type="file"
            accept=".zip,application/zip,application/x-zip-compressed"
            className="hidden"
            onChange={(e) => acceptDroppedFiles(e.target.files)}
          />

          <button
            type="button"
            onClick={() => uploadInputRef.current?.click()}
            onDragOver={(e) => {
              e.preventDefault();
              setDragOver(true);
            }}
            onDragLeave={() => setDragOver(false)}
            onDrop={(e) => {
              e.preventDefault();
              setDragOver(false);
              acceptDroppedFiles(e.dataTransfer.files);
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
                <p className="text-sm font-medium break-all">{uploadFile.name}</p>
                <p className="text-xs text-muted-foreground">
                  {(uploadFile.size / 1024).toFixed(1)} KB · click to choose a different file
                </p>
              </div>
            ) : (
              <p className="text-sm text-muted-foreground">
                Drag and drop or click to upload
              </p>
            )}
          </button>

          <div className="space-y-2">
            <p className="text-sm font-medium">File requirements</p>
            <ul className="space-y-1.5 text-sm text-muted-foreground">
              <li className="flex gap-2">
                <span className="text-muted-foreground/60">•</span>
                <span>
                  <code className="text-foreground">.zip</code> file that includes a{" "}
                  <code className="text-foreground">SKILL.md</code> at the root level
                </span>
              </li>
              <li className="flex gap-2">
                <span className="text-muted-foreground/60">•</span>
                <span>
                  <code className="text-foreground">SKILL.md</code> contains a skill name
                  and description formatted in YAML
                </span>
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
              Read more about creating skills
            </a>
          </div>

          {uploadError && (
            <p className="rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive break-words">
              {uploadError}
            </p>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <Button
              variant="outline"
              onClick={() => handleUploadOpenChange(false)}
              disabled={uploading}
            >
              Cancel
            </Button>
            <Button
              onClick={handleUploadConfirm}
              disabled={!uploadFile || uploading}
            >
              {uploading ? (
                <>
                  <Loader2 className="h-4 w-4 mr-2 animate-spin" />
                  Uploading…
                </>
              ) : (
                "Upload"
              )}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <AlertDialog open={!!deleteTarget} onOpenChange={() => setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Remove Skill</AlertDialogTitle>
            <AlertDialogDescription>
              Remove <strong>{deleteTarget?.name}</strong> from{" "}
              {deleteTarget?.scope === "global"
                ? t("agent.skills.scopeGlobal")
                : t("agent.skills.scopeUser")}{" "}
              installed skills?
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={handleDelete}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            >
              Remove
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <ConfigureSkillDialog
        skill={configureTarget}
        existing={configureTarget ? skillEntries[configureTarget.name] : undefined}
        onClose={() => setConfigureTarget(null)}
        onSaved={() => {
          setConfigureTarget(null);
          fetchSkills();
        }}
      />
    </div>
  );
}

function isSkillEntryConfigured(entry?: SkillEntryView) {
  if (!entry || entry.enabled === false) return false;
  if (entry.apiKey) return true;
  return Object.values(entry.env || {}).some((value) => value.trim() !== "");
}

function ScopeBadge({ scope }: { scope?: SkillInfo["scope"] }) {
  const { t } = useLocale();
  if (!scope) return null;
  const label =
    scope === "global"
      ? t("agent.skills.scopeGlobal")
      : scope === "user"
        ? t("agent.skills.scopeUser")
        : t("agent.skills.scopeAgent");
  const tone =
    scope === "global"
      ? "border-zinc-500/40 text-zinc-400"
      : scope === "user"
        ? "border-blue-500/40 text-blue-400"
        : "border-violet-500/40 text-violet-400";
  return (
    <Badge variant="outline" className={`text-[10px] ${tone}`}>
      {label}
    </Badge>
  );
}
