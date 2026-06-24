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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { AlertTriangle, Pencil, Plus, Server, Trash2 } from "lucide-react";
import {
  getAgent,
  getAgentConfig,
  getMe,
  updateAgent,
  type MCPServerConfig,
} from "@/lib/api";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { useAgentName } from "@/hooks/use-agent-name";
import { useLocale } from "@/i18n";

type MCPEntry = { name: string } & MCPServerConfig;

export default function AgentMCPPage() {
  const agentId = useAgentIdFromURL();
  const agentName = useAgentName(agentId);
  const router = useRouter();
  const { t } = useLocale();
  const [servers, setServers] = useState<Record<string, MCPServerConfig>>({});
  const [loading, setLoading] = useState(true);
  const [editOpen, setEditOpen] = useState(false);
  const [editEntry, setEditEntry] = useState<MCPEntry | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null);
  const [isHosted, setIsHosted] = useState(false);

  const fetchConfig = useCallback(async () => {
    if (!agentId) return;
    setLoading(true);
    try {
      const agent = await getAgent(agentId);
      if (!agent || agent.role === "viewer") {
        router.replace(`/agents/${agentId}/skills/`);
        return;
      }
      const [cfg, me] = await Promise.all([
        getAgentConfig(agentId),
        getMe().catch(() => null),
      ]);
      setServers(cfg.mcpServers ?? {});
      setIsHosted(me?.deployMode === "hosted");
    } finally {
      setLoading(false);
    }
  }, [agentId, router]);

  useEffect(() => {
    fetchConfig();
  }, [fetchConfig]);

  const saveServers = async (next: Record<string, MCPServerConfig>) => {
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
  const hasStdio = entries.some(([, cfg]) => cfg.type === "stdio");

  return (
    <div className="p-6 space-y-6 max-w-5xl mx-auto">
      {isHosted && hasStdio && (
        <div className="flex items-start gap-2 rounded-lg border border-yellow-500/30 bg-yellow-500/5 p-3 text-sm">
          <AlertTriangle className="w-4 h-4 mt-0.5 shrink-0 text-yellow-500" />
          <div>
            <span className="font-medium">
              {t("mcpPage.cloudWarningTitle")}
            </span>{" "}
            {t("mcpPage.cloudWarningBodyPrefix")} <strong>http</strong>{" "}
            {t("mcpPage.cloudWarningBodySuffix")}
          </div>
        </div>
      )}

      <div className="flex items-start justify-between gap-4">
        <div>
          <h2 className="text-xl font-semibold">{t("mcpPage.title")}</h2>
          <p className="text-sm text-muted-foreground mt-1">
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
        <div className="rounded-lg border border-dashed p-12 text-center text-muted-foreground">
          <Server className="w-10 h-10 mx-auto mb-3 opacity-40" />
          <p>{t("mcpPage.noServers")}</p>
          <p className="text-xs mt-1">
            {t("mcpPage.noServersDescription")}
          </p>
        </div>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {entries.map(([name, cfg]) => (
            <div key={name} className="rounded-lg border bg-card p-4 space-y-2">
              <div className="flex items-start justify-between gap-2">
                <div className="flex items-center gap-2 min-w-0">
                  <Server className="w-4 h-4 shrink-0 text-muted-foreground" />
                  <span className="font-medium truncate">{name}</span>
                </div>
                <Badge variant="secondary" className="shrink-0 text-xs">
                  {cfg.type}
                </Badge>
              </div>
              <div className="text-xs text-muted-foreground truncate">
                {cfg.type === "http"
                  ? cfg.url || t("mcpPage.noUrl")
                  : [cfg.command, ...(cfg.args ?? [])].filter(Boolean).join(" ")}
              </div>
              {cfg.env && Object.keys(cfg.env).length > 0 && (
                <div className="text-xs text-muted-foreground">
                  {t("mcpPage.envKeys")}: {Object.keys(cfg.env).join(", ")}
                </div>
              )}
              {cfg.headers && Object.keys(cfg.headers).length > 0 && (
                <div className="text-xs text-muted-foreground">
                  {t("mcpPage.headerKeys")}:{" "}
                  {Object.keys(cfg.headers).join(", ")}
                </div>
              )}
              <div className="flex gap-1 pt-1">
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7"
                  onClick={() => {
                    setEditEntry({ name, ...cfg });
                    setEditOpen(true);
                  }}
                >
                  <Pencil className="w-3.5 h-3.5" />
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-7 w-7 text-destructive"
                  onClick={() => setDeleteTarget(name)}
                >
                  <Trash2 className="w-3.5 h-3.5" />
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
  const [type, setType] = useState<"http" | "stdio">("stdio");
  const [url, setUrl] = useState("");
  const [command, setCommand] = useState("");
  const [args, setArgs] = useState("");
  const [envText, setEnvText] = useState("");
  const [headersText, setHeadersText] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!open) return;
    if (initial) {
      setName(initial.name);
      setType(initial.type || "stdio");
      setUrl(initial.url ?? "");
      setCommand(initial.command ?? "");
      setArgs((initial.args ?? []).join(" "));
      setEnvText(kvToText(initial.env));
      setHeadersText(kvToText(initial.headers));
    } else {
      setName("");
      setType("stdio");
      setUrl("");
      setCommand("");
      setArgs("");
      setEnvText("");
      setHeadersText("");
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

    const entry: MCPEntry = { name: trimName, type };
    if (type === "http") {
      if (!url.trim()) {
        setError(t("mcpPage.urlRequired"));
        return;
      }
      entry.url = url.trim();
      const headers = textToKV(headersText);
      if (Object.keys(headers).length > 0) entry.headers = headers;
    } else {
      if (!command.trim()) {
        setError(t("mcpPage.commandRequired"));
        return;
      }
      entry.command = command.trim();
      const argText = args.trim();
      if (argText) entry.args = splitArgs(argText);
      const env = textToKV(envText);
      if (Object.keys(env).length > 0) entry.env = env;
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
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>
            {initial ? t("mcpPage.editTitle") : t("mcpPage.addTitle")}
          </DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label>{t("mcpPage.name")}</Label>
            <Input
              placeholder={t("mcpPage.namePlaceholder")}
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
          </div>

          <div className="space-y-1.5">
            <Label>{t("mcpPage.type")}</Label>
            <Select
              value={type}
              onValueChange={(value) => setType(value as "http" | "stdio")}
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="stdio">stdio</SelectItem>
                <SelectItem value="http">http</SelectItem>
              </SelectContent>
            </Select>
          </div>

          {type === "http" ? (
            <>
              <div className="space-y-1.5">
                <Label>{t("mcpPage.url")}</Label>
                <Input
                  placeholder={t("mcpPage.urlPlaceholder")}
                  value={url}
                  onChange={(event) => setUrl(event.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label>
                  {t("mcpPage.headers")}{" "}
                  <span className="text-muted-foreground font-normal">
                    {t("mcpPage.kvHint")}
                  </span>
                </Label>
                <textarea
                  className="flex w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 min-h-[60px] resize-y"
                  placeholder={t("mcpPage.headersPlaceholder")}
                  value={headersText}
                  onChange={(event) => setHeadersText(event.target.value)}
                  rows={3}
                />
              </div>
            </>
          ) : (
            <>
              <div className="space-y-1.5">
                <Label>{t("mcpPage.command")}</Label>
                <Input
                  placeholder={t("mcpPage.commandPlaceholder")}
                  value={command}
                  onChange={(event) => setCommand(event.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label>
                  {t("mcpPage.arguments")}{" "}
                  <span className="text-muted-foreground font-normal">
                    {t("mcpPage.argumentsHint")}
                  </span>
                </Label>
                <Input
                  placeholder={t("mcpPage.argumentsPlaceholder")}
                  value={args}
                  onChange={(event) => setArgs(event.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label>
                  {t("mcpPage.environment")}{" "}
                  <span className="text-muted-foreground font-normal">
                    {t("mcpPage.kvHint")}
                  </span>
                </Label>
                <textarea
                  className="flex w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 min-h-[60px] resize-y"
                  placeholder={t("mcpPage.environmentPlaceholder")}
                  value={envText}
                  onChange={(event) => setEnvText(event.target.value)}
                  rows={3}
                />
              </div>
            </>
          )}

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

function kvToText(kv?: Record<string, string>): string {
  if (!kv) return "";
  return Object.entries(kv)
    .map(([key, value]) => `${key}=${value}`)
    .join("\n");
}

function textToKV(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const idx = trimmed.indexOf("=");
    if (idx <= 0) continue;
    out[trimmed.slice(0, idx).trim()] = trimmed.slice(idx + 1);
  }
  return out;
}

function splitArgs(text: string): string[] {
  return text.split(/\s+/).filter(Boolean);
}
