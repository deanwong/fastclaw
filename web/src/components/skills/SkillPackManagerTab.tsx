"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import {
  AlertCircle,
  Download,
  FileUp,
  Loader2,
  Package,
  Pencil,
  Plus,
  Puzzle,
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
import { Textarea } from "@/components/ui/textarea";
import {
  createSkillPack,
  deleteSkillPack,
  deleteSkillPackSkill,
  getSkillPackAgents,
  getSkillPacks,
  getSkillPackSkills,
  skillPackSkillDownloadUrl,
  updateSkillPack,
  uploadSkill,
  type SkillInfo,
  type SkillPackAgentRef,
  type SkillPackInfo,
} from "@/lib/api";
import { useLocale } from "@/i18n";
import { cn } from "@/lib/utils";

// Client-side mirror of the backend packIDRE
// (internal/setup/skill_install.go): lowercase alphanumeric plus internal
// hyphens, 1-64 chars. Keeps a typo from round-tripping to a 400.
const PACK_ID_RE = /^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$/;

// SkillPackManagerTab is the admin-only pack curation surface: create /
// edit / delete packs and manage the skills inside each. The reserved
// "global" pack is shown but cannot be edited or deleted (backend guards).
export function SkillPackManagerTab() {
  const { t } = useLocale();
  const [packs, setPacks] = useState<SkillPackInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [editPack, setEditPack] = useState<SkillPackInfo | null>(null);
  const [deletePack, setDeletePack] = useState<SkillPackInfo | null>(null);

  const refresh = useCallback(() => {
    setLoading(true);
    setError(null);
    return getSkillPacks()
      .then((list) => {
        setPacks(list);
        setSelectedId((cur) => {
          if (cur && list.some((p) => p.id === cur)) return cur;
          return list[0]?.id ?? null;
        });
      })
      .catch((err) =>
        setError(err instanceof Error ? err.message : t("skillPacks.loadFailed")),
      )
      .finally(() => setLoading(false));
  }, [t]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    refresh();
  }, [refresh]);

  const selected = packs.find((p) => p.id === selectedId) || null;

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-3">
        <p className="text-sm text-muted-foreground">{t("skillPacks.manageHelp")}</p>
        <Button onClick={() => setCreateOpen(true)}>
          <Plus className="mr-2 h-4 w-4" />
          {t("skillPacks.create")}
        </Button>
      </div>

      {error && (
        <div className="flex items-center gap-2 rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          <AlertCircle className="h-4 w-4 shrink-0" />
          {error}
        </div>
      )}

      {loading ? (
        <div className="flex min-h-64 flex-col items-center justify-center rounded-lg border border-border bg-card px-6 text-center text-muted-foreground">
          <Loader2 className="h-8 w-8 animate-spin" />
          <p className="mt-3 text-sm font-medium">{t("skillPacks.loading")}</p>
        </div>
      ) : (
        <div className="grid gap-4 md:grid-cols-[280px_1fr]">
          <div className="flex flex-col gap-2">
            {packs.map((pack) => (
              <button
                key={pack.id}
                type="button"
                onClick={() => setSelectedId(pack.id)}
                className={cn(
                  "flex flex-col gap-1 rounded-lg border p-3 text-left transition-colors",
                  pack.id === selectedId
                    ? "border-primary/40 bg-primary/5"
                    : "border-border bg-card hover:bg-muted/30",
                )}
              >
                <div className="flex items-center gap-2">
                  <Package className="h-4 w-4 shrink-0 text-primary" />
                  <span className="truncate text-sm font-semibold">
                    {pack.title || pack.id}
                  </span>
                  {pack.reserved && (
                    <Badge variant="outline" className="text-[10px] text-muted-foreground">
                      {t("skillPacks.reserved")}
                    </Badge>
                  )}
                </div>
                <div className="flex items-center justify-between">
                  <span className="truncate text-xs text-muted-foreground">
                    {pack.id}
                  </span>
                  <Badge variant="outline" className="text-[10px] text-muted-foreground">
                    {t("skillPacks.skillCount", { count: pack.skillCount })}
                  </Badge>
                </div>
              </button>
            ))}
          </div>

          {selected ? (
            <PackDetail
              pack={selected}
              onEdit={() => setEditPack(selected)}
              onDelete={() => setDeletePack(selected)}
              onChanged={refresh}
            />
          ) : (
            <div className="flex min-h-64 flex-col items-center justify-center rounded-lg border border-border bg-card px-6 text-center text-muted-foreground">
              <Package className="h-8 w-8" />
              <p className="mt-3 text-sm font-medium">{t("skillPacks.noPacks")}</p>
            </div>
          )}
        </div>
      )}

      <PackFormDialog
        mode="create"
        open={createOpen}
        onOpenChange={setCreateOpen}
        onSaved={(id) => {
          setCreateOpen(false);
          setSelectedId(id);
          refresh();
        }}
      />
      <PackFormDialog
        mode="edit"
        open={!!editPack}
        pack={editPack || undefined}
        onOpenChange={(open) => !open && setEditPack(null)}
        onSaved={() => {
          setEditPack(null);
          refresh();
        }}
      />
      <DeletePackDialog
        pack={deletePack}
        onOpenChange={(open) => !open && setDeletePack(null)}
        onDeleted={() => {
          setDeletePack(null);
          setSelectedId(null);
          refresh();
        }}
      />
    </div>
  );
}

function PackDetail({
  pack,
  onEdit,
  onDelete,
  onChanged,
}: {
  pack: SkillPackInfo;
  onEdit: () => void;
  onDelete: () => void;
  onChanged: () => void;
}) {
  const { t } = useLocale();
  const [skills, setSkills] = useState<SkillInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [usedBy, setUsedBy] = useState<SkillPackAgentRef[] | null>(null);

  const refresh = useCallback(() => {
    setLoading(true);
    setError(null);
    return getSkillPackSkills(pack.id)
      .then((list) => setSkills(list))
      .catch((err) => {
        setSkills([]);
        setError(err instanceof Error ? err.message : t("skillPacks.loadSkillsFailed"));
      })
      .finally(() => setLoading(false));
  }, [pack.id, t]);

  useEffect(() => {
    refresh();
  }, [refresh]);

  useEffect(() => {
    // Usage count is advisory (shown as a badge); the reserved global
    // pack isn't explicitly selected per-agent, so skip the lookup.
    if (pack.reserved) {
      setUsedBy(null);
      return;
    }
    let cancelled = false;
    getSkillPackAgents(pack.id)
      .then((refs) => {
        if (!cancelled) setUsedBy(refs);
      })
      .catch(() => {
        if (!cancelled) setUsedBy(null);
      });
    return () => {
      cancelled = true;
    };
  }, [pack.id, pack.reserved]);

  const handleDelete = async (name: string) => {
    setDeleting(name);
    setError(null);
    try {
      const resp = await deleteSkillPackSkill(pack.id, name);
      if (resp && resp.ok === false) {
        setError(resp.error || t("skillPacks.deleteSkillFailed"));
        return;
      }
      refresh();
      onChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("skillPacks.deleteSkillFailed"));
    } finally {
      setDeleting(null);
    }
  };

  return (
    // min-w-0 lets this grid item (the 1fr column) shrink below its
    // content's intrinsic width. Without it, a long skill name/description
    // forces the column wider than the viewport and the whole row overflows.
    <div className="flex min-w-0 flex-col gap-3 rounded-lg border border-border bg-card p-4">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="truncate text-base font-semibold">{pack.title || pack.id}</h3>
          <p className="mt-0.5 text-xs text-muted-foreground">{pack.id}</p>
          {pack.description && (
            <p className="mt-1 text-sm text-muted-foreground">{pack.description}</p>
          )}
          {!pack.reserved && usedBy !== null && (
            <Badge variant="outline" className="mt-2 text-[10px] text-muted-foreground">
              {t("skillPacks.usedBy", { count: usedBy.length })}
            </Badge>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button
            variant="outline"
            size="sm"
            onClick={() => setUploadOpen(true)}
          >
            <Upload className="mr-2 h-4 w-4" />
            {t("skillPacks.addSkill")}
          </Button>
          {!pack.reserved && (
            <>
              <Button variant="ghost" size="icon" className="h-8 w-8" onClick={onEdit} title={t("skillPacks.edit")}>
                <Pencil className="h-4 w-4" />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                className="h-8 w-8 text-muted-foreground hover:text-destructive"
                onClick={onDelete}
                title={t("skillPacks.delete")}
              >
                <Trash2 className="h-4 w-4" />
              </Button>
            </>
          )}
        </div>
      </div>

      {error && (
        <div className="flex items-center gap-2 rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          <AlertCircle className="h-4 w-4 shrink-0" />
          {error}
        </div>
      )}

      {loading ? (
        <div className="inline-flex items-center gap-2 py-6 text-xs text-muted-foreground">
          <Loader2 className="h-3.5 w-3.5 animate-spin" />
          {t("skillPacks.loadingSkills")}
        </div>
      ) : skills.length === 0 ? (
        <div className="flex min-h-32 flex-col items-center justify-center rounded-lg border border-dashed border-border px-6 text-center text-muted-foreground">
          <Puzzle className="h-6 w-6" />
          <p className="mt-2 text-sm">{t("skillPacks.emptyPack")}</p>
        </div>
      ) : (
        <div className="flex flex-col divide-y divide-border rounded-lg border border-border">
          {skills.map((skill) => (
            <div key={skill.name} className="flex items-center justify-between gap-3 p-3">
              <div className="flex min-w-0 flex-1 items-start gap-2">
                <Puzzle className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />
                <div className="min-w-0 flex-1">
                  <p className="break-words text-sm font-medium">{skill.name}</p>
                  {skill.description && (
                    <p className="break-words text-xs text-muted-foreground">
                      {skill.description}
                    </p>
                  )}
                </div>
              </div>
              <div className="flex shrink-0 items-center gap-1">
                <a
                  className="inline-flex h-8 w-8 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                  title={t("skillHub.downloadZip")}
                  href={skillPackSkillDownloadUrl(pack.id, skill.name)}
                  download={`${skill.name}.zip`}
                >
                  <Download className="h-4 w-4" />
                </a>
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-8 w-8 text-muted-foreground hover:text-destructive"
                  onClick={() => handleDelete(skill.name)}
                  disabled={deleting === skill.name}
                  title={t("skillPacks.delete")}
                >
                  {deleting === skill.name ? (
                    <Loader2 className="h-4 w-4 animate-spin" />
                  ) : (
                    <Trash2 className="h-4 w-4" />
                  )}
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}

      <PackUploadDialog
        packId={pack.id}
        open={uploadOpen}
        onOpenChange={setUploadOpen}
        onUploaded={() => {
          setUploadOpen(false);
          refresh();
          onChanged();
        }}
      />
    </div>
  );
}

function PackFormDialog({
  mode,
  open,
  pack,
  onOpenChange,
  onSaved,
}: {
  mode: "create" | "edit";
  open: boolean;
  pack?: SkillPackInfo;
  onOpenChange: (open: boolean) => void;
  onSaved: (id: string) => void;
}) {
  const { t } = useLocale();
  const [id, setId] = useState("");
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setId(mode === "edit" ? pack?.id || "" : "");
      setTitle(pack?.title || "");
      setDescription(pack?.description || "");
      setError(null);
    }
  }, [open, mode, pack]);

  const handleSave = async () => {
    const trimmedId = id.trim();
    if (mode === "create") {
      if (!PACK_ID_RE.test(trimmedId) || trimmedId === "global") {
        setError(t("skillPacks.invalidId"));
        return;
      }
    }
    setSaving(true);
    setError(null);
    try {
      const resp =
        mode === "create"
          ? await createSkillPack(trimmedId, title.trim(), description.trim())
          : await updateSkillPack(pack!.id, title.trim(), description.trim());
      if (!resp.ok) {
        setError(resp.error || t("skillPacks.saveFailed"));
        return;
      }
      onSaved(mode === "create" ? trimmedId : pack!.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("skillPacks.saveFailed"));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            {mode === "create" ? t("skillPacks.createTitle") : t("skillPacks.editTitle")}
          </DialogTitle>
          <DialogDescription>
            {mode === "create"
              ? t("skillPacks.createDescription")
              : t("skillPacks.editDescription")}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          {mode === "create" && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="pack-id" className="text-xs">
                {t("skillPacks.idLabel")}
              </Label>
              <Input
                id="pack-id"
                value={id}
                onChange={(e) => setId(e.target.value)}
                placeholder="research"
                autoFocus
              />
              <p className="text-[11px] text-muted-foreground">
                {t("skillPacks.idHint")}
              </p>
            </div>
          )}
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pack-title" className="text-xs">
              {t("skillPacks.titleLabel")}
            </Label>
            <Input
              id="pack-title"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder={t("skillPacks.titlePlaceholder")}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pack-desc" className="text-xs">
              {t("skillPacks.descriptionLabel")}
            </Label>
            <Textarea
              id="pack-desc"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder={t("skillPacks.descriptionPlaceholder")}
              rows={3}
            />
          </div>
          {error && <p className="text-sm text-destructive">{error}</p>}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t("common.cancel")}
          </Button>
          <Button onClick={handleSave} disabled={saving}>
            {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
            {t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function DeletePackDialog({
  pack,
  onOpenChange,
  onDeleted,
}: {
  pack: SkillPackInfo | null;
  onOpenChange: (open: boolean) => void;
  onDeleted: () => void;
}) {
  const { t } = useLocale();
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [affected, setAffected] = useState<SkillPackAgentRef[] | null>(null);

  useEffect(() => {
    if (!pack) {
      setAffected(null);
      setError(null);
      return;
    }
    let cancelled = false;
    // Fetch the delete blast radius so the admin sees which agents lose
    // this pack before confirming.
    getSkillPackAgents(pack.id)
      .then((refs) => {
        if (!cancelled) setAffected(refs);
      })
      .catch(() => {
        if (!cancelled) setAffected([]);
      });
    return () => {
      cancelled = true;
    };
  }, [pack]);

  const handleDelete = async () => {
    if (!pack) return;
    setDeleting(true);
    setError(null);
    try {
      const resp = await deleteSkillPack(pack.id);
      if (!resp.ok) {
        setError(resp.error || t("skillPacks.deleteFailed"));
        return;
      }
      onDeleted();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("skillPacks.deleteFailed"));
    } finally {
      setDeleting(false);
    }
  };

  return (
    <Dialog open={!!pack} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("skillPacks.deleteTitle")}</DialogTitle>
          <DialogDescription>
            {t("skillPacks.deleteConfirm", { pack: pack?.title || pack?.id || "" })}
          </DialogDescription>
        </DialogHeader>
        {affected && affected.length > 0 && (
          <div className="rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">
            <p className="font-medium">
              {t("skillPacks.deleteImpact", { count: affected.length })}
            </p>
            <ul className="mt-1 list-disc pl-4 text-xs">
              {affected.slice(0, 8).map((a) => (
                <li key={a.id}>{a.name || a.id}</li>
              ))}
            </ul>
            {affected.length > 8 && (
              <p className="mt-1 text-xs">
                {t("skillPacks.deleteImpactMore", { count: affected.length - 8 })}
              </p>
            )}
          </div>
        )}
        {error && <p className="text-sm text-destructive">{error}</p>}
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t("common.cancel")}
          </Button>
          <Button variant="destructive" onClick={handleDelete} disabled={deleting}>
            {deleting && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
            {t("skillPacks.delete")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function PackUploadDialog({
  packId,
  open,
  onOpenChange,
  onUploaded,
}: {
  packId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onUploaded: () => void;
}) {
  const { t } = useLocale();
  const inputRef = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<File | null>(null);
  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setFile(null);
      setError(null);
    }
  }, [open]);

  const handleUpload = async () => {
    if (!file) return;
    setUploading(true);
    setError(null);
    try {
      const resp = await uploadSkill(file, undefined, undefined, "pack", packId);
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
          <DialogTitle>{t("skillPacks.addSkill")}</DialogTitle>
          <DialogDescription>{t("skillHub.uploadDescription")}</DialogDescription>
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

        <button
          type="button"
          onClick={() => inputRef.current?.click()}
          className="flex w-full flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-border bg-muted/20 px-4 py-8 text-center transition-colors hover:bg-muted/40"
        >
          <FileUp className="h-8 w-8 text-muted-foreground" />
          <span className="text-sm font-medium">
            {file ? file.name : t("skillHub.chooseSkillZip")}
          </span>
          <span className="text-xs text-muted-foreground">
            {t("skillHub.skillRootRequirement")}
          </span>
        </button>

        {error && <p className="mt-3 text-sm text-destructive">{error}</p>}

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t("common.cancel")}
          </Button>
          <Button onClick={handleUpload} disabled={!file || uploading}>
            {uploading ? (
              <Loader2 className="mr-2 h-4 w-4 animate-spin" />
            ) : (
              <Upload className="mr-2 h-4 w-4" />
            )}
            {t("common.upload")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
