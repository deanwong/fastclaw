"use client";

import { useEffect, useState, useCallback, useMemo } from "react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Save, Check, Loader2, RotateCcw } from "lucide-react";
import { apiFetch } from "@/lib/api";

import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { useAgentName } from "@/hooks/use-agent-name";
import { useLocale } from "@/i18n";

// FileState mirrors the backend's GET response: `content` is what's
// effectively loaded, `source` says where it came from, and `baseContent`
// (only set when source==="db" with a different owner row to revert to)
// is what the user would fall back to on Revert.
//
//   - "db":      the caller's own per-user override row (USER.md /
//                MEMORY.md only) — distinct from the owner's content.
//   - "owner":   the agent owner's row, the canonical "shared template"
//                — what identity files (SOUL/IDENTITY/BOOTSTRAP/...)
//                always render as, and what per-user files fall back to.
//   - "fs":      legacy filesystem default. Kept for back-compat.
//   - "default": neither caller nor owner row exists; tab is empty.
type FileSource = "db" | "owner" | "fs" | "default";
type FileState = { content: string; source: FileSource; baseContent?: string };

// File names are static; defined at module level so they never cause
// unnecessary re-renders or recreate the loadAll closure.
const CUSTOMIZE_FILE_NAMES = [
  "SOUL.md",
  "IDENTITY.md",
  "USER.md",
  "TOOLS.md",
  "BOOTSTRAP.md",
  "HEARTBEAT.md",
  "MEMORY.md",
  "AGENTS.md",
] as const;

export default function AgentCustomizePage() {
  const agentId = useAgentIdFromURL();
  const agentName = useAgentName(agentId);
  const { t } = useLocale();
  const [activeTab, setActiveTab] = useState<typeof CUSTOMIZE_FILE_NAMES[number]>("SOUL.md");

  // Build the display labels from translations. useMemo so the array
  // reference stays stable across re-renders that don't change the locale.
  const CUSTOMIZE_FILES = useMemo(() => [
    { name: "SOUL.md" as const,      label: t("agent.customize.fileSoul") },
    { name: "IDENTITY.md" as const,  label: t("agent.customize.fileIdentity") },
    { name: "USER.md" as const,      label: t("agent.customize.fileUser") },
    { name: "TOOLS.md" as const,     label: t("agent.customize.fileTools") },
    { name: "BOOTSTRAP.md" as const, label: t("agent.customize.fileBootstrap") },
    { name: "HEARTBEAT.md" as const, label: t("agent.customize.fileHeartbeat") },
    { name: "MEMORY.md" as const,    label: t("agent.customize.fileMemory") },
    { name: "AGENTS.md" as const,    label: t("agent.customize.fileAgents") },
  ], [t]);

  const [files, setFiles] = useState<Record<string, FileState>>({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);

  // useCallback so the function reference is stable and the useEffect
  // below doesn't re-run on every render.
  const loadAll = useCallback(async () => {
    const entries = await Promise.all(
      CUSTOMIZE_FILE_NAMES.map(async (name) => {
        try {
          const res = await apiFetch(`/api/agents/${agentId}/system-files/${name}`);
          if (res.ok) {
            const data = await res.json();
            return [
              name,
              {
                content: data.content || "",
                source: (data.source || "default") as FileSource,
                baseContent: data.baseContent,
              },
            ] as [string, FileState];
          }
        } catch {}
        return [name, { content: "", source: "default" as FileSource }] as [string, FileState];
      })
    );
    setFiles(Object.fromEntries(entries));
  }, [agentId]);

  useEffect(() => {
    setLoading(true);
    loadAll().then(() => setLoading(false));
  }, [loadAll]);

  const active = files[activeTab];

  const handleSave = async () => {
    setSaving(true);
    try {
      await apiFetch(`/api/agents/${agentId}/system-files/${activeTab}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ content: active?.content || "" }),
      });
      setSaved(true);
      setTimeout(() => setSaved(false), 2000);
      // Reload so source/baseContent stay accurate after save.
      loadAll();
    } catch {}
    setSaving(false);
  };

  // Revert deletes the DB override so the runtime falls back to the FS base
  // shipped with the agent definition. Only meaningful when source==="db"
  // AND a baseContent exists (otherwise the tab just becomes empty).
  const handleRevert = async () => {
    if (!active || active.source !== "db") return;
    if (!confirm(`Revert ${activeTab} to the repo base? Your edits will be discarded.`)) return;
    setSaving(true);
    try {
      await apiFetch(`/api/agents/${agentId}/system-files/${activeTab}`, {
        method: "DELETE",
      });
      await loadAll();
    } catch {}
    setSaving(false);
  };

  if (loading) {
    return (
      <div className="p-6 space-y-4">
        <Skeleton className="h-8 w-48" />
        <Skeleton className="h-96 w-full" />
      </div>
    );
  }

  const sourceBadge = (source: FileSource | undefined) => {
    if (source === "db") {
      return (
        <span className="text-xs px-2 py-0.5 rounded-md border border-amber-500/30 text-amber-600">
          {t("agent.customize.editedBadge")}
        </span>
      );
    }
    if (source === "fs") {
      return (
        <span className="text-xs px-2 py-0.5 rounded-md border border-emerald-500/30 text-emerald-600">
          {t("agent.customize.fromRepoBadge")}
        </span>
      );
    }
    return null;
  };

  return (
    <div className="p-6 max-w-4xl mx-auto">
      <div className="flex items-center justify-between mb-4">
        <div>
          <h2 className="text-2xl font-semibold tracking-tight">{t("agent.customize.title")}</h2>
          <p className="text-sm text-muted-foreground mt-1">
            {t("agent.customize.subtitle")} <strong>{agentName}</strong>
          </p>
        </div>
        <div className="flex gap-2">
          {active?.source === "db" && (
            <Button
              onClick={handleRevert}
              disabled={saving}
              variant="outline"
              title={
                active.baseContent
                  ? "Discard your edits and revert to the file shipped in the repo"
                  : "Discard your edits (no repo base for this file — tab will become empty)"
              }
            >
              <RotateCcw className="h-4 w-4 mr-2" /> {t("agent.customize.revert")}
            </Button>
          )}
          <Button
            onClick={handleSave}
            disabled={saving}
            variant={saved ? "outline" : "default"}
            className={saved ? "border-emerald-500/30 text-emerald-600" : ""}
          >
            {saved ? (
              <><Check className="h-4 w-4 mr-2" /> {t("agent.customize.saved")}</>
            ) : saving ? (
              <><Loader2 className="h-4 w-4 mr-2 animate-spin" /> {t("agent.customize.saving")}</>
            ) : (
              <><Save className="h-4 w-4 mr-2" /> {t("agent.customize.save")}</>
            )}
          </Button>
        </div>
      </div>

      {/* Tabs */}
      <div className="flex gap-1 border-b border-border mb-4 overflow-x-auto">
        {CUSTOMIZE_FILES.map((f) => (
          <button
            key={f.name}
            onClick={() => setActiveTab(f.name)}
            className={`px-3 py-2 text-sm font-medium whitespace-nowrap border-b-2 transition-colors flex items-center gap-2 ${
              activeTab === f.name
                ? "border-primary text-primary"
                : "border-transparent text-muted-foreground hover:text-foreground"
            }`}
          >
            {f.label}
            {files[f.name]?.source === "db" && (
              <span className="size-1.5 rounded-full bg-amber-500" />
            )}
          </button>
        ))}
      </div>

      {/* Active-tab status line — only shows when there's something
          actionable to say (override active / loaded from repo). The
          "default" case (empty + no repo base) is silent.
          Reserve fixed height (h-6) to prevent layout shifts ("jumping")
          when switching between tabs with and without badges. */}
      <div className="flex items-center gap-2 h-6 mb-2 text-xs text-muted-foreground">
        {(active?.source === "db" || active?.source === "fs") && (
          <>
            {sourceBadge(active?.source)}
            {active?.source === "db" && active.baseContent && (
              <span>Override active — repo base is {active.baseContent.length} chars.</span>
            )}
            {active?.source === "fs" && (
              <span>Loaded from <code>{`<agent home>/${activeTab}`}</code>. Editing creates a per-agent override.</span>
            )}
          </>
        )}
      </div>

      {/* Editor */}
      <textarea
        value={active?.content || ""}
        onChange={(e) =>
          setFiles((prev) => ({
            ...prev,
            [activeTab]: { ...(prev[activeTab] || { source: "default" }), content: e.target.value },
          }))
        }
        spellCheck={false}
        className="w-full rounded-lg border border-border bg-card px-4 py-3 font-mono text-sm leading-relaxed outline-none focus:ring-1 focus:ring-primary/30 resize-none"
        // Bounded so the editor stays a reasonable size inside the
        // Settings dialog (85vh modal) — the previous
        // `calc(100vh - 240px)` made the textarea swallow nearly the
        // whole dialog. The clamp keeps the standalone /customize/
        // page usable too: still grows on tall screens, but stops
        // short of "fills the viewport".
        style={{ height: "min(55vh, 480px)", minHeight: 280 }}
        placeholder={`# ${activeTab}\n\nWrite your content here...`}
      />
    </div>
  );
}
