"use client";

import { useEffect, useState } from "react";
import {
  listApikeys,
  createApikey,
  deleteApikey,
  rotateApikey,
  setApikeyAgents,
  apiFetch,
  type ApikeyType,
} from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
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
import { KeyRound, RotateCw, Trash2, Copy, Check, Plus } from "lucide-react";
import { useLocale } from "@/i18n";

interface ApiKey {
  id: string;
  userId: string;
  name?: string;
  key: string;
  type: ApikeyType;
  agents: string[];
  createdAt: string;
}

interface MeResponse {
  user?: { role?: string };
}

interface AgentMeta {
  id: string;
  name: string;
}

function extractIssuedToken(res: { token?: string; key?: string; apikey?: { key?: string } }) {
  return res.token || res.key || res.apikey?.key || "";
}

export default function ApikeysPage() {
  const { t, formatDateTime } = useLocale();
  const [keys, setKeys] = useState<ApiKey[]>([]);
  const [agents, setAgents] = useState<AgentMeta[]>([]);
  const [isSuperAdmin, setIsSuperAdmin] = useState(false);
  const [error, setError] = useState("");
  const [createName, setCreateName] = useState("");
  const [createType, setCreateType] = useState<ApikeyType>("user");
  const [createAgents, setCreateAgents] = useState<string[]>([]);
  const [showToken, setShowToken] = useState<{ id: string; token: string } | null>(null);
  const [copied, setCopied] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<ApiKey | null>(null);
  const [rotateTarget, setRotateTarget] = useState<ApiKey | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [scopeTarget, setScopeTarget] = useState<ApiKey | null>(null);
  const [scopeAgents, setScopeAgents] = useState<string[]>([]);

  async function refresh() {
    setError("");
    const r = await listApikeys();
    if (r.apikeys) setKeys(r.apikeys);
    if (r.error) setError(r.error);
    const a = await apiFetch("/api/agents");
    const aj = await a.json();
    if (aj.agents) setAgents(aj.agents);
    const me = await apiFetch("/api/me");
    const mj = (await me.json()) as MeResponse;
    setIsSuperAdmin(mj?.user?.role === "super_admin");
  }
  useEffect(() => {
    refresh();
  }, []);

  async function handleCreate(e: React.FormEvent) {
    e.preventDefault();
    setError("");
    if (!createName.trim()) return;
    if (createType === "agent" && createAgents.length === 0) {
      setError("Select at least one agent");
      return;
    }
    const res = await createApikey({
      name: createName.trim(),
      type: createType,
      agentIds: createType === "agent" ? createAgents : undefined,
    });
    if (res.error) {
      setError(res.error);
      return;
    }
    const issuedToken = extractIssuedToken(res);
    if (issuedToken) setShowToken({ id: res.apikey.id, token: issuedToken });
    setCreateName("");
    setCreateType("user");
    setCreateAgents([]);
    setCreateOpen(false);
    refresh();
  }

  async function handleDelete(row: ApiKey) {
    const res = await deleteApikey(row.id);
    if (res.error) setError(res.error);
    setDeleteTarget(null);
    refresh();
  }

  async function handleRotate(id: string) {
    const res = await rotateApikey(id);
    if (res.error) {
      setError(res.error);
      setRotateTarget(null);
      return;
    }
    const issuedToken = extractIssuedToken(res);
    if (issuedToken) setShowToken({ id, token: issuedToken });
    setRotateTarget(null);
    refresh();
  }

  async function handleSetAgents(id: string, agentIds: string[]) {
    const res = await setApikeyAgents(id, agentIds);
    if (res.error) setError(res.error);
    refresh();
  }

  function openScopeDialog(k: ApiKey) {
    setScopeTarget(k);
    setScopeAgents(k.agents || []);
  }

  async function saveScope() {
    if (!scopeTarget) return;
    if (scopeAgents.length === 0) {
      setError("type=agent keys need at least one agent");
      return;
    }
    await handleSetAgents(scopeTarget.id, scopeAgents);
    setScopeTarget(null);
  }

  async function copyToken() {
    if (!showToken) return;
    try {
      await navigator.clipboard.writeText(showToken.token);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      setError(t("apikeys.copyTokenFailed"));
    }
  }

  function openCreateDialog() {
    setCreateName("");
    setCreateType("user");
    setCreateAgents([]);
    setError("");
    setCreateOpen(true);
  }

  function typeBadgeVariant(t: ApikeyType): "default" | "secondary" | "outline" {
    if (t === "admin") return "default";
    if (t === "user") return "secondary";
    return "outline";
  }

  return (
    <div className="p-6 space-y-6 max-w-5xl mx-auto">
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-2xl font-semibold tracking-tight">{t("apikeys.title")}</h2>
          <p className="text-sm text-muted-foreground mt-1">
            {t("apikeys.subtitle")}
          </p>
        </div>
        <Button onClick={openCreateDialog}>
          <Plus className="h-4 w-4 mr-2" />
          {t("apikeys.addKeyButton")}
        </Button>
      </div>

      {showToken && (
        <Card className="border-amber-500/40 bg-amber-500/5">
          <CardContent className="space-y-3 pt-6">
            <p className="text-sm font-medium">{t("apikeys.tokenIssued")}</p>
            <div className="flex items-center gap-2">
              <code className="flex-1 break-all rounded border bg-background px-3 py-2 font-mono text-xs">
                {showToken.token}
              </code>
              <Button size="sm" variant="outline" onClick={copyToken}>
                {copied ? <Check className="size-4" /> : <Copy className="size-4" />}
              </Button>
            </div>
            <Button size="sm" variant="ghost" onClick={() => setShowToken(null)}>
              {t("apikeys.gotIt")}
            </Button>
          </CardContent>
        </Card>
      )}

      {error && (
        <Card className="border-destructive/40 bg-destructive/5">
          <CardContent className="pt-6">
            <p className="text-sm text-destructive">{error}</p>
          </CardContent>
        </Card>
      )}

      {keys.length === 0 ? (
        <div className="rounded-lg border border-border bg-card">
          <div className="flex flex-col items-center justify-center py-16">
            <div className="flex h-14 w-14 items-center justify-center rounded-2xl bg-primary/10 mb-4">
              <KeyRound className="h-7 w-7 text-primary" />
            </div>
            <p className="text-sm text-muted-foreground mb-1">{t("apikeys.noKeysTitle")}</p>
            <p className="text-xs text-muted-foreground/60 mb-4">
              {t("apikeys.noKeysSubtitle")}
            </p>
            <Button variant="outline" size="sm" onClick={openCreateDialog}>
              <Plus className="h-4 w-4 mr-2" />
              {t("apikeys.addKeyButton")}
            </Button>
          </div>
        </div>
      ) : (
        <div className="rounded-lg border border-border bg-card overflow-hidden">
          <Table>
            <TableHeader>
              <TableRow>
                  <TableHead>{t("apikeys.nameCol")}</TableHead>
                  <TableHead>{t("apikeys.typeCol")}</TableHead>
                  <TableHead>{t("apikeys.keyCol")}</TableHead>
                  <TableHead>{t("apikeys.scopeCol")}</TableHead>
                  <TableHead>{t("apikeys.createdCol")}</TableHead>
                  <TableHead className="text-right">{t("common.actions")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {keys.map((k) => (
                <TableRow key={k.id}>
                  <TableCell className="font-medium">{k.name || k.id}</TableCell>
                  <TableCell>
                    <Badge variant={typeBadgeVariant(k.type)} className="text-xs">
                      {k.type}
                    </Badge>
                  </TableCell>
                  <TableCell>
                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{k.key}</code>
                  </TableCell>
                  <TableCell>
                    {k.type === "admin" ? (
                      <span className="text-xs text-muted-foreground">{t("apikeys.allAgentsPlatform")}</span>
                    ) : k.type === "user" ? (
                      <span className="text-xs text-muted-foreground">{t("apikeys.allYourAgents")}</span>
                    ) : (
                      <ScopeChips
                        selectedIds={k.agents || []}
                        agents={agents}
                        onClick={() => openScopeDialog(k)}
                      />
                    )}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {new Date(k.createdAt).toLocaleString()}
                  </TableCell>
                  <TableCell className="text-right">
                    <div className="flex justify-end gap-1">
                      <Button size="icon" variant="ghost" onClick={() => setRotateTarget(k)} title="Rotate">
                        <RotateCw className="size-4" />
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        className="text-destructive hover:text-destructive"
                        onClick={() => setDeleteTarget(k)}
                        title="Delete"
                      >
                        <Trash2 className="size-4" />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{t("apikeys.addKeyTitle")}</DialogTitle>
            <DialogDescription>
              {t("apikeys.addKeyDesc")}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleCreate} className="space-y-4 py-2">
            <div className="space-y-1.5">
              <Label htmlFor="key-name">{t("apikeys.nameLabel")}</Label>
              <Input
                id="key-name"
                value={createName}
                onChange={(e) => setCreateName(e.target.value)}
                placeholder="e.g. thinkany-web"
                autoFocus
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t("apikeys.typeCol")}</Label>
              <div className="space-y-2">
                {isSuperAdmin && (
                  <TypeOption
                    value="admin"
                    selected={createType}
                    onSelect={setCreateType}
                    title="Admin"
                  description={t("apikeys.typeAdminDesc")}
                  />
                )}
                <TypeOption
                  value="user"
                  selected={createType}
                  onSelect={setCreateType}
                  title={t("apikeys.typeUserTitle")}
                  description={t("apikeys.typeUserDesc")}
                />
                <TypeOption
                  value="agent"
                  selected={createType}
                  onSelect={setCreateType}
                  title={t("apikeys.typeAgentTitle")}
                  description={t("apikeys.typeAgentDesc")}
                />
              </div>
            </div>
            {createType === "agent" && (
              <div className="space-y-1.5">
                <Label>{t("apikeys.allowedAgents")}</Label>
                {agents.length === 0 ? (
                  <p className="text-xs text-muted-foreground">
                    {t("apikeys.noAgents")}
                  </p>
                ) : (
                  <div className="flex flex-wrap gap-2">
                    {agents.map((a) => {
                      const active = createAgents.includes(a.id);
                      return (
                        <button
                          key={a.id}
                          type="button"
                          onClick={() =>
                            setCreateAgents((l) =>
                              l.includes(a.id) ? l.filter((x) => x !== a.id) : [...l, a.id],
                            )
                          }
                          className={
                            "rounded-md border px-2.5 py-1 text-xs transition " +
                            (active
                              ? "border-primary bg-primary/10 text-primary"
                              : "border-border hover:bg-muted")
                          }
                        >
                          {a.name || a.id}
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            )}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>
                {t("common.cancel")}
              </Button>
              <Button
                type="submit"
                disabled={
                  !createName.trim() || (createType === "agent" && createAgents.length === 0)
                }
              >
                {t("apikeys.createKeyBtn")}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog open={deleteTarget !== null} onOpenChange={(o) => !o && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("apikeys.deleteTitle")}?</AlertDialogTitle>
            <AlertDialogDescription>
              <code className="rounded bg-muted px-1.5 py-0.5 text-xs">{deleteTarget?.name || deleteTarget?.id}</code>{" "}
              will stop working immediately for any client using it.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction onClick={() => deleteTarget && handleDelete(deleteTarget)}>{t("apikeys.deleteBtn")}</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={rotateTarget !== null} onOpenChange={(o) => !o && setRotateTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("apikeys.rotateTitle")}?</AlertDialogTitle>
            <AlertDialogDescription>
              The current token for{" "}
              <code className="rounded bg-muted px-1.5 py-0.5 text-xs">{rotateTarget?.name || rotateTarget?.id}</code>{" "}
              will stop working immediately. A new token will be issued and shown once.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction onClick={() => rotateTarget && handleRotate(rotateTarget.id)}>
              {t("apikeys.rotateBtn")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <Dialog open={scopeTarget !== null} onOpenChange={(o) => !o && setScopeTarget(null)}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{t("apikeys.editScopeTitle")}</DialogTitle>
            <DialogDescription>
              {scopeTarget?.name || scopeTarget?.id} — toggle which agents this key may operate on.
            </DialogDescription>
          </DialogHeader>
          <div className="py-2">
            {agents.length === 0 ? (
              <p className="text-xs text-muted-foreground">{t("apikeys.noAgentsAvailable")}</p>
            ) : (
              <div className="flex flex-wrap gap-2">
                {agents.map((a) => {
                  const active = scopeAgents.includes(a.id);
                  return (
                    <button
                      key={a.id}
                      type="button"
                      onClick={() =>
                        setScopeAgents((l) =>
                          l.includes(a.id) ? l.filter((x) => x !== a.id) : [...l, a.id],
                        )
                      }
                      className={
                        "rounded-md border px-2.5 py-1 text-xs transition " +
                        (active
                          ? "border-primary bg-primary/10 text-primary"
                          : "border-border hover:bg-muted")
                      }
                    >
                      {a.name || a.id}
                    </button>
                  );
                })}
              </div>
            )}
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setScopeTarget(null)}>
              {t("common.cancel")}
            </Button>
            <Button type="button" onClick={saveScope} disabled={scopeAgents.length === 0}>
              {t("common.save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function ScopeChips({
  selectedIds,
  agents,
  onClick,
}: {
  selectedIds: string[];
  agents: AgentMeta[];
  onClick: () => void;
}) {
  const { t } = useLocale();
  const selected = selectedIds
    .map((id) => agents.find((a) => a.id === id))
    .filter((a): a is AgentMeta => !!a);
  const max = 3;
  const shown = selected.slice(0, max);
  const overflow = selected.length - shown.length;
  return (
    <button
      type="button"
      onClick={onClick}
      className="flex flex-wrap items-center gap-1.5 rounded-md p-1 -m-1 hover:bg-muted/60 transition"
      title={t("apikeys.editScopeTitle")}
    >
      {selected.length === 0 && (
        <span className="text-xs text-muted-foreground italic">{t("apikeys.noAgentsScope")}</span>
      )}
      {shown.map((a) => (
        <Badge key={a.id} variant="default" className="text-xs">
          {a.name || a.id}
        </Badge>
      ))}
      {overflow > 0 && (
        <Badge variant="secondary" className="text-xs">
          +{overflow}
        </Badge>
      )}
    </button>
  );
}

function TypeOption({
  value,
  selected,
  onSelect,
  title,
  description,
}: {
  value: ApikeyType;
  selected: ApikeyType;
  onSelect: (v: ApikeyType) => void;
  title: string;
  description: string;
}) {
  const active = value === selected;
  return (
    <button
      type="button"
      onClick={() => onSelect(value)}
      className={
        "w-full rounded-md border px-3 py-2 text-left transition " +
        (active
          ? "border-primary bg-primary/10"
          : "border-border hover:bg-muted")
      }
    >
      <span className="text-sm font-medium">{title}</span>
      <p className="mt-1 text-xs text-muted-foreground">{description}</p>
    </button>
  );
}
