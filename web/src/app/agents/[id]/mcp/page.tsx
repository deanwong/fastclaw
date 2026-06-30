"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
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
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Globe2, KeyRound, Pencil, Plus, Server, Trash2 } from "lucide-react";
import {
  getAgent,
  getAgentConfig,
  updateAgent,
  type MCPServerConfig,
} from "@/lib/api";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { useAgentName } from "@/hooks/use-agent-name";
import { useLocale } from "@/i18n";

type HTTPMCPServerConfig = MCPServerConfig & {
  type: "http";
  url: string;
};
type MCPEntry = { name: string } & HTTPMCPServerConfig;
type HeaderRow = { id: string; key: string; value: string };

export default function AgentMCPPage() {
  const agentId = useAgentIdFromURL();
  const agentName = useAgentName(agentId);
  const router = useRouter();
  const { t } = useLocale();
  const [servers, setServers] = useState<Record<string, HTTPMCPServerConfig>>({});
  const [loading, setLoading] = useState(true);
  const [editOpen, setEditOpen] = useState(false);
  const [editEntry, setEditEntry] = useState<MCPEntry | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null);

  const fetchConfig = useCallback(async () => {
    if (!agentId) return;
    setLoading(true);
    try {
      const agent = await getAgent(agentId);
      if (!agent || agent.role === "viewer") {
        router.replace(`/agents/${agentId}/skills/`);
        return;
      }
      const cfg = await getAgentConfig(agentId);
      const normalized = normalizeHTTPServers(cfg.mcpServers as Record<string, unknown> | undefined);
      setServers(normalized.servers);
      if (normalized.changed) {
        await updateAgent(agentId, { mcpServers: normalized.servers });
      }
    } finally {
      setLoading(false);
    }
  }, [agentId, router]);

  useEffect(() => {
    fetchConfig();
  }, [fetchConfig]);

  const saveServers = async (next: Record<string, HTTPMCPServerConfig>) => {
    await updateAgent(agentId, { mcpServers: next });
    setServers(next);
  };

  const handleSaveEntry = async (entry: MCPEntry) => {
    const { name, ...cfg } = entry;
    if (editEntry && editEntry.name !== name) {
      const next = { ...servers };
      delete next[editEntry.name];
      next[name] = cfg;
      await saveServers(next);
    } else {
      await saveServers({ ...servers, [name]: cfg });
    }
    setEditOpen(false);
    setEditEntry(null);
  };

  const handleDelete = async (name: string) => {
    const next = { ...servers };
    delete next[name];
    await saveServers(next);
    setDeleteTarget(null);
  };

  if (loading) {
    return (
      <div className="p-6 space-y-6 max-w-5xl mx-auto">
        <Skeleton className="h-10 w-48" />
        <Skeleton className="h-48 w-full" />
      </div>
    );
  }

  const entries = Object.entries(servers);

  return (
    <div className="p-6 space-y-6 max-w-5xl mx-auto">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <h2 className="text-xl font-semibold">{t("mcpPage.title")}</h2>
            <Badge variant="outline" className="text-xs">HTTP</Badge>
          </div>
          <p className="text-sm text-muted-foreground mt-1 max-w-2xl">
            {t("mcpPage.description", {
              agent: agentName || t("mcpPage.thisAgent"),
            })}
          </p>
        </div>
        <Button
          size="sm"
          onClick={() => {
            setEditEntry(null);
            setEditOpen(true);
          }}
        >
          <Plus className="w-4 h-4 mr-1" /> {t("mcpPage.addServer")}
        </Button>
      </div>

      {entries.length === 0 ? (
        <div className="rounded-lg border border-dashed bg-card/40 px-6 py-14 text-center text-muted-foreground">
          <Server className="w-10 h-10 mx-auto mb-3 opacity-40" />
          <p className="text-sm font-medium text-foreground">{t("mcpPage.noServers")}</p>
          <p className="text-xs mt-1">
            {t("mcpPage.noServersDescription")}
          </p>
        </div>
      ) : (
        <div className="rounded-lg border bg-card">
          {entries.map(([name, cfg]) => (
            <div
              key={name}
              className="flex flex-col gap-3 border-b p-4 last:border-b-0 sm:flex-row sm:items-center sm:justify-between"
            >
              <div className="min-w-0 flex-1 space-y-2">
                <div className="flex min-w-0 items-center gap-2">
                  <Server className="h-4 w-4 shrink-0 text-muted-foreground" />
                  <span className="truncate font-medium">{name}</span>
                  <Badge variant="secondary" className="shrink-0 text-xs">
                    HTTP
                  </Badge>
                </div>
                <div className="flex min-w-0 items-center gap-2 text-xs text-muted-foreground">
                  <Globe2 className="h-3.5 w-3.5 shrink-0" />
                  <span className="truncate">
                    {cfg.url || t("mcpPage.noUrl")}
                  </span>
                </div>
                {cfg.headers && Object.keys(cfg.headers).length > 0 && (
                  <div className="flex min-w-0 items-center gap-2 text-xs text-muted-foreground">
                    <KeyRound className="h-3.5 w-3.5 shrink-0" />
                    <span className="truncate">
                      {t("mcpPage.headerKeys")}:{" "}
                      {Object.keys(cfg.headers).join(", ")}
                    </span>
                  </div>
                )}
              </div>
              <div className="flex shrink-0 justify-end gap-1">
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-8 w-8"
                  onClick={() => {
                    setEditEntry({ name, ...cfg });
                    setEditOpen(true);
                  }}
                  title={t("mcpPage.editTitle")}
                >
                  <Pencil className="h-3.5 w-3.5" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-8 w-8 text-destructive"
                  onClick={() => setDeleteTarget(name)}
                  title={t("mcpPage.remove")}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}

      <MCPEditDialog
        open={editOpen}
        onOpenChange={(open) => {
          if (!open) setEditEntry(null);
          setEditOpen(open);
        }}
        initial={editEntry}
        existingNames={Object.keys(servers)}
        onSave={handleSaveEntry}
      />

      <AlertDialog
        open={!!deleteTarget}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("mcpPage.removeTitle")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("mcpPage.removeDescriptionPrefix")}{" "}
              <strong>{deleteTarget}</strong>{" "}
              {t("mcpPage.removeDescriptionSuffix")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("mcpPage.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground"
              onClick={() => deleteTarget && handleDelete(deleteTarget)}
            >
              {t("mcpPage.remove")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

function MCPEditDialog({
  open,
  onOpenChange,
  initial,
  existingNames,
  onSave,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initial: MCPEntry | null;
  existingNames: string[];
  onSave: (entry: MCPEntry) => Promise<void>;
}) {
  const { t } = useLocale();
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [headers, setHeaders] = useState<HeaderRow[]>([]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!open) return;
    if (initial) {
      setName(initial.name);
      setUrl(initial.url ?? "");
      setHeaders(kvToRows(initial.headers));
    } else {
      setName("");
      setUrl("");
      setHeaders([]);
    }
    setError("");
  }, [open, initial]);

  const handleSubmit = async () => {
    const trimName = name.trim();
    if (!trimName) {
      setError(t("mcpPage.nameRequired"));
      return;
    }
    if (!initial && existingNames.includes(trimName)) {
      setError(t("mcpPage.duplicateName"));
      return;
    }
    if (initial && initial.name !== trimName && existingNames.includes(trimName)) {
      setError(t("mcpPage.duplicateName"));
      return;
    }

    const trimmedURL = url.trim();
    if (!trimmedURL) {
      setError(t("mcpPage.urlRequired"));
      return;
    }
    if (!isHTTPURL(trimmedURL)) {
      setError(t("mcpPage.invalidUrl"));
      return;
    }
    const headerResult = rowsToKV(headers, t);
    if (headerResult.error) {
      setError(headerResult.error);
      return;
    }
    const entry: MCPEntry = {
      name: trimName,
      type: "http",
      url: trimmedURL,
    };
    if (Object.keys(headerResult.headers).length > 0) {
      entry.headers = headerResult.headers;
    }

    setSaving(true);
    try {
      await onSave(entry);
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("mcpPage.saveFailed"));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {initial ? t("mcpPage.editTitle") : t("mcpPage.addTitle")}
          </DialogTitle>
        </DialogHeader>
        <div className="space-y-5">
          <div className="grid gap-4 sm:grid-cols-[220px_1fr]">
            <div className="space-y-1.5">
              <Label>{t("mcpPage.name")}</Label>
              <Input
                placeholder={t("mcpPage.namePlaceholder")}
                value={name}
                onChange={(event) => setName(event.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t("mcpPage.url")}</Label>
              <Input
                placeholder={t("mcpPage.urlPlaceholder")}
                value={url}
                onChange={(event) => setUrl(event.target.value)}
              />
            </div>
          </div>

          <div className="space-y-1.5">
            <div className="flex items-center justify-between gap-3">
              <div>
                <Label>{t("mcpPage.headers")}</Label>
                <p className="mt-1 text-xs text-muted-foreground">
                  {t("mcpPage.headersHint")}
                </p>
              </div>
              <div className="flex shrink-0 gap-2">
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setHeaders((prev) => [
                    ...prev,
                    { id: nextHeaderID(), key: "Authorization", value: "Bearer $TOKEN" },
                  ])}
                >
                  <KeyRound className="mr-1.5 h-3.5 w-3.5" />
                  {t("mcpPage.addAuthHeader")}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setHeaders((prev) => [
                    ...prev,
                    { id: nextHeaderID(), key: "", value: "" },
                  ])}
                >
                  <Plus className="mr-1.5 h-3.5 w-3.5" />
                  {t("mcpPage.addHeader")}
                </Button>
              </div>
            </div>

            {headers.length === 0 ? (
              <div className="rounded-lg border border-dashed bg-muted/20 px-3 py-6 text-center text-xs text-muted-foreground">
                {t("mcpPage.noHeaders")}
              </div>
            ) : (
              <div className="space-y-2">
                {headers.map((row) => (
                  <div
                    key={row.id}
                    className="grid gap-2 sm:grid-cols-[180px_1fr_auto]"
                  >
                    <Input
                      aria-label={t("mcpPage.headerName")}
                      placeholder={t("mcpPage.headerNamePlaceholder")}
                      value={row.key}
                      onChange={(event) => {
                        const value = event.target.value;
                        setHeaders((prev) => prev.map((item) =>
                          item.id === row.id ? { ...item, key: value } : item,
                        ));
                      }}
                    />
                    <Input
                      aria-label={t("mcpPage.headerValue")}
                      placeholder={t("mcpPage.headerValuePlaceholder")}
                      value={row.value}
                      onChange={(event) => {
                        const value = event.target.value;
                        setHeaders((prev) => prev.map((item) =>
                          item.id === row.id ? { ...item, value } : item,
                        ));
                      }}
                    />
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      className="h-8 w-8 text-destructive"
                      onClick={() => setHeaders((prev) => prev.filter((item) => item.id !== row.id))}
                      title={t("mcpPage.removeHeader")}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                ))}
              </div>
            )}
          </div>

          {error && <p className="text-sm text-destructive">{error}</p>}

          <div className="flex justify-end gap-2 pt-2">
            <Button variant="outline" onClick={() => onOpenChange(false)}>
              {t("mcpPage.cancel")}
            </Button>
            <Button onClick={handleSubmit} disabled={saving}>
              {saving
                ? t("mcpPage.saving")
                : initial
                  ? t("mcpPage.save")
                  : t("mcpPage.add")}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

let headerIDSeq = 0;

function nextHeaderID(): string {
  headerIDSeq += 1;
  return `header-${Date.now()}-${headerIDSeq}`;
}

function normalizeHTTPServers(raw?: Record<string, unknown>): {
  servers: Record<string, HTTPMCPServerConfig>;
  changed: boolean;
} {
  const servers: Record<string, HTTPMCPServerConfig> = {};
  let changed = false;
  for (const [name, value] of Object.entries(raw ?? {})) {
    if (!isPlainObject(value)) {
      changed = true;
      continue;
    }
    const type = value.type;
    const url = typeof value.url === "string" ? value.url.trim() : "";
    if (type !== "http" || !isHTTPURL(url)) {
      changed = true;
      continue;
    }
    const headers = sanitizeHeaders(value.headers);
    servers[name] = {
      type: "http",
      url,
      ...(Object.keys(headers).length > 0 ? { headers } : {}),
    };
    const sourceKeys = Object.keys(value).sort().join(",");
    const keptKeys = Object.keys(servers[name]).sort().join(",");
    if (sourceKeys !== keptKeys || value.url !== url || !headersEqual(value.headers, headers)) {
      changed = true;
    }
  }
  return { servers, changed };
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function isHTTPURL(value: string): boolean {
  try {
    const parsed = new URL(value);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

function sanitizeHeaders(value: unknown): Record<string, string> {
  if (!isPlainObject(value)) return {};
  const out: Record<string, string> = {};
  for (const [key, rawValue] of Object.entries(value)) {
    if (typeof rawValue !== "string") continue;
    const trimmedKey = key.trim();
    const trimmedValue = rawValue.trim();
    if (!trimmedKey || !trimmedValue) continue;
    out[trimmedKey] = trimmedValue;
  }
  return out;
}

function headersEqual(raw: unknown, normalized: Record<string, string>): boolean {
  if (!isPlainObject(raw)) return Object.keys(normalized).length === 0;
  const sanitized = sanitizeHeaders(raw);
  const left = Object.entries(sanitized).sort(([a], [b]) => a.localeCompare(b));
  const right = Object.entries(normalized).sort(([a], [b]) => a.localeCompare(b));
  return JSON.stringify(left) === JSON.stringify(right);
}

function kvToRows(kv?: Record<string, string>): HeaderRow[] {
  return Object.entries(kv ?? {}).map(([key, value]) => ({
    id: nextHeaderID(),
    key,
    value,
  }));
}

function rowsToKV(
  rows: HeaderRow[],
  t: (key: string) => string,
): { headers: Record<string, string>; error?: string } {
  const out: Record<string, string> = {};
  const seen = new Set<string>();
  for (const row of rows) {
    const key = row.key.trim();
    const value = row.value.trim();
    if (!key && !value) continue;
    if (!key || !value) {
      return { headers: {}, error: t("mcpPage.incompleteHeader") };
    }
    const normalized = key.toLowerCase();
    if (seen.has(normalized)) {
      return { headers: {}, error: t("mcpPage.duplicateHeader") };
    }
    seen.add(normalized);
    out[key] = value;
  }
  return { headers: out };
}
