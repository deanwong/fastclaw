"use client";

import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Brain, Plus, Pencil, Trash2, Check, Cpu, Loader2 } from "lucide-react";
import {
  getAgent,
  getConfig,
  updateConfig,
  getMe,
  testProvider,
  testStoredProvider,
  listProviders,
  createProvider,
  updateProvider,
  deleteProvider,
  type ModelEntry,
  type ProviderRow,
} from "@/lib/api";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { useLocale } from "@/i18n";
import {
  API_TYPE_LABELS,
  AUTH_TYPE_LABELS,
  PROVIDER_LABELS,
  PROVIDER_PRESETS,
  applyMaaSPreset,
  defaultProfileDisplayName,
  modelContextWindow,
  presetModelIds,
  providerPresetConfig,
  providerPresetKey,
  usesBuiltInApiBase,
  usesLockedTransport,
  vendorDisplayName,
} from "@/lib/provider-presets";

interface ProviderEntry {
  id: string;          // configs row id — required for PUT/DELETE
  name: string;        // profileId/configs.name
  profileId: string;
  vendorId: string;
  vendorDisplayName: string;
  displayName: string;
  apiBase: string;
  apiKey: string;      // unmasked draft (only set while editing)
  maskedKey: string;   // server-returned masked key for display
  apiType: string;
  authType: string;
  models: ModelEntry[];
  // scope tells the row apart from the inherited (system) ones a regular
  // user is allowed to see but not mutate. "system" and "agent" rows
  // render with an Inherited badge and disabled edit/delete; "user" rows
  // are the caller's own and fully editable. "agent" only shows up when
  // the page is mounted inside an agent context (chatter viewing a
  // shared agent whose owner enabled shareModelConfig).
  scope: "system" | "user" | "agent";
}

function emptyModel(): ModelEntry {
  return {
    id: "",
    name: "",
    reasoning: false,
    input: ["text"],
    cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
    contextWindow: 200000,
    maxTokens: 8192,
  };
}

// presetModelRows produces ready-to-edit ModelEntry rows for the IDs
// declared on a preset, so the dialog opens with common models already
// filled in instead of an empty list.
function presetModelRows(preset: string): ModelEntry[] {
  const ids = presetModelIds(preset);
  return ids.map((id) => ({
    ...emptyModel(),
    id,
    name: id,
    contextWindow: modelContextWindow(id),
  }));
}

export default function ModelsPage() {
  // Agent context is auto-detected from the URL. The standalone /models
  // page lives outside any /agents/<id>/ path, so the hook returns
  // "default" and we render the plain user-scope view. When this same
  // component is mounted inside the agent settings dialog (chatter
  // viewing a shared agent), the URL is /agents/<id>/... and we pick up
  // the id here — the inheritance chain then includes the agent-scope
  // model + providers (when the owner enabled shareModelConfig).
  const urlAgentId = useAgentIdFromURL();
  const { t } = useLocale();
  const inAgentContext = urlAgentId !== "default" && urlAgentId !== "";
  const [agentName, setAgentName] = useState("");
  const [agentScopeModel, setAgentScopeModel] = useState("");
  const [agentShares, setAgentShares] = useState(false);

  const [providers, setProviders] = useState<ProviderEntry[]>([]);
  const [model, setModel] = useState("");
  // System-only resolution from /api/config?meta. For super_admin this
  // equals `model` always (they ARE system); for regular users it's the
  // value they'd inherit if their user-scope override were cleared. Used
  // only for the Inheriting/Override badge + caption.
  const [systemDefault, setSystemDefault] = useState("");
  const [maasProviderKey, setMaaSProviderKey] = useState("TalentsView");
  const [allowedVendors, setAllowedVendors] = useState<Array<{ id: string; displayName: string }>>([]);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);

  // Caller identity drives which scope this page reads/writes:
  //   - super_admin → system scope (shared across all users)
  //   - regular user → user scope (private to themselves)
  // No UI toggle — admins who want a private provider should configure it
  // outside the admin role; users can't see system providers from here
  // because the backend rejects the read for non-admins anyway.
  const [me, setMe] = useState<{ id: string; role: string } | null>(null);
  const isSuperAdmin = me?.role === "super_admin";
  const writeScope: "system" | "user" = isSuperAdmin ? "system" : "user";
  const writeScopeId = isSuperAdmin ? "" : (me?.id || "");

  // Dialog state
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editingName, setEditingName] = useState<string | null>(null);
  // editingId disambiguates rows when admin's "shared" provider and a
  // user's "private" override happen to share the same name. The find()
  // helpers always match by id; editingName remains for display only.
  const [editingId, setEditingId] = useState<string | null>(null);
  const [formVendorId, setFormVendorId] = useState("TalentsView");
  const [formDisplayName, setFormDisplayName] = useState("");
  const [formApiBase, setFormApiBase] = useState("");
  const [formApiKey, setFormApiKey] = useState("");
  const [formApiType, setFormApi] = useState("openai-chat");
  const [formAuthType, setFormAuthType] = useState("api-key");
  const [formModels, setFormModels] = useState<ModelEntry[]>([]);
  // Per-model test results keyed by model index in formModels. We test
  // every configured model so the user sees which model IDs the provider
  // actually exposes — a single "ping the base URL" check would mask
  // typos in any individual model id.
  type ModelTestResult = { status: "idle" | "testing" | "success" | "error"; error?: string };
  const [modelTests, setModelTests] = useState<Record<number, ModelTestResult>>({});
  const [batchTesting, setBatchTesting] = useState(false);

  // Add/Update is gated on every non-empty model having a green test
  // result. Empty model rows are ignored (they get filtered out at
  // save), an explicit "no models configured" provider is allowed
  // through (rare but legal — e.g. seeding before the catalog is known).
  const cleanModelRows = formModels
    .map((m, idx) => ({ idx, id: m.id.trim() }))
    .filter((t) => t.id);
  const allModelsPassed =
    cleanModelRows.length === 0 ||
    cleanModelRows.every((t) => modelTests[t.idx]?.status === "success");
  const formUsesBuiltInApiBase = usesBuiltInApiBase(formVendorId);
  const formUsesLockedTransport = usesLockedTransport(formVendorId);
  const providerSelectionLabel = (providerId: string, modelId?: string) => {
    const provider = providers.find((p) => p.name === providerId || p.profileId === providerId);
    const vendorLabel = provider?.vendorDisplayName || vendorDisplayName(providerId, providerId);
    const profileLabel = provider?.displayName || providerId;
    if (!modelId) return `${vendorLabel} / ${profileLabel}`;
    const modelLabel = provider?.models.find((m) => m.id === modelId)?.name || modelId;
    return `${vendorLabel} / ${profileLabel} / ${modelLabel}`;
  };
  const parseModelRef = (ref: string) => {
    const [providerId, ...rest] = ref.split("/");
    return { providerId, modelId: rest.join("/") || undefined };
  };
  const currentModelLabel = (() => {
    const { providerId, modelId } = parseModelRef(model);
    return model ? providerSelectionLabel(providerId, modelId || undefined) : "";
  })();

  // Collect all provider/model options for the default-model dropdown.
  // Dedupe on `provider/modelId` and walk inner→outer scope so the more
  // specific row wins the label when two rows share a name (e.g. an
  // agent-scope "openai" override shadowing the system "openai").
  // providers[] is already pre-sorted agent → user → system by
  // fetchConfig, so the natural traversal order is correct.
  const allModelOptions: { value: string; label: string }[] = (() => {
    const seen = new Set<string>();
    const out: { value: string; label: string }[] = [];
    for (const p of providers) {
      for (const m of p.models) {
        const value = `${p.name}/${m.id}`;
        if (seen.has(value)) continue;
        seen.add(value);
        out.push({ value, label: `${p.vendorDisplayName} / ${p.displayName} / ${m.name || m.id}` });
      }
    }
    return out;
  })();

  // Providers are stored in the configs table and only round-trip through
  // the dedicated /api/providers endpoints — POST /api/config silently
  // ignores the providers map. agents.defaults.model is read off the
  // merged /api/config response (so it picks up system+user overlay) but
  // written back through the same endpoint. Keep the two writes split so
  // an empty default-model field doesn't blow away provider rows, and a
  // provider mutation doesn't accidentally clear the default model.
  const fetchConfig = async (
    asAdmin: boolean,
    userId: string,
  ) => {
    setLoading(true);
    try {
      // Admin: system is the source of truth.
      // Regular user: system (inherited) + own user-scope rows.
      // Agent context (chatter on a shared agent): also pull the agent
      //   record + agent-scope providers. The latter is gated on
      //   shareModelConfig=true server-side; a 403 just means sharing is
      //   off and we render the plain user-scope view.
      const [cfg, sysRes, userRes, agentRec, agentRes] = await Promise.all([
        getConfig().catch(() => null),
        listProviders("system", "").catch(() => null),
        asAdmin ? Promise.resolve(null) : listProviders("user", userId).catch(() => null),
        inAgentContext ? getAgent(urlAgentId).catch(() => null) : Promise.resolve(null),
        inAgentContext ? listProviders("agent", urlAgentId).catch(() => null) : Promise.resolve(null),
      ]);
      const sysRows: ProviderRow[] = (sysRes && Array.isArray(sysRes.providers))
        ? (sysRes.providers as ProviderRow[])
        : [];
      const userRows: ProviderRow[] = (userRes && Array.isArray(userRes.providers))
        ? (userRes.providers as ProviderRow[])
        : [];
      const agentRows: ProviderRow[] = (agentRes && Array.isArray(agentRes.providers))
        ? (agentRes.providers as ProviderRow[])
        : [];
      const toEntry = (r: ProviderRow, sc: "system" | "user" | "agent"): ProviderEntry => ({
        id: r.id,
        name: r.name,
        profileId: r.profileId || r.name,
        vendorId: r.vendorId,
        vendorDisplayName: r.vendorDisplayName || vendorDisplayName(r.vendorId, r.vendorId),
        displayName: r.displayName || r.name,
        apiBase: r.apiBase || "",
        apiKey: "",
        maskedKey: r.apiKey || "",
        apiType: r.apiType || "openai-chat",
        authType: r.authType || "bearer-token",
        models: r.models || [],
        scope: sc,
      });
      // Order: agent (most specific) → user → system. Read-only "agent"
      // rows only appear for non-owners viewing a shared agent (the
      // owner sees the dedicated AgentModelsPage that owns agent-scope
      // editing); we still skip them for admins because admin's
      // standalone /models page is system-scope only.
      const entries: ProviderEntry[] = asAdmin
        ? sysRows.map((r) => toEntry(r, "system"))
        : [
            ...agentRows.map((r) => toEntry(r, "agent")),
            ...userRows.map((r) => toEntry(r, "user")),
            ...sysRows.map((r) => toEntry(r, "system")),
          ];
      setProviders(entries);

      const validModels = new Set(entries.flatMap((p) => p.models.map((m) => `${p.name}/${m.id}`)));
      
      let loadedModel = cfg?.agents?.defaults?.model || "";
      if (loadedModel && !validModels.has(loadedModel)) {
        loadedModel = "";
        // Self-heal the database in the background to prevent a deleted provider's
        // string from persisting and confusing the runtime.
        updateConfig({ agents: { defaults: { model: "" } } }).catch((err) =>
          console.warn("Failed to clean up orphaned default model", err)
        );
      }
      
      let loadedSystemDefault = cfg?.meta?.systemDefaultModel || "";
      if (loadedSystemDefault && !validModels.has(loadedSystemDefault)) {
        loadedSystemDefault = "";
      }

      const effFallback = inAgentContext && agentShares && agentScopeModel 
        ? agentScopeModel 
        : loadedSystemDefault;

      if (!loadedModel && !effFallback) {
        const allAvailable = entries.flatMap((p) => p.models.map((m) => `${p.name}/${m.id}`));
        if (allAvailable.length > 0) {
          loadedModel = allAvailable[0];
          updateConfig({ agents: { defaults: { model: loadedModel } } }).catch((err) =>
            console.warn("Failed to auto-select default model", err)
          );
        }
      }

      setModel(loadedModel);
      setSystemDefault(loadedSystemDefault);

      setMaaSProviderKey(applyMaaSPreset(cfg?.meta?.maasProvider));
      setAllowedVendors(cfg?.meta?.providerVendors || []);
      const ag = (agentRec as { agent?: { name?: string; model?: string; shareModelConfig?: boolean } } | null)?.agent;
      setAgentName(ag?.name || "");
      setAgentScopeModel(ag?.model || "");
      setAgentShares(!!ag?.shareModelConfig);
    } finally {
      setLoading(false);
    }
  };

  // Resolve identity first, then fetch — admin gets system only, regular
  // user gets the union (system inherited + own user-scope rows).
  useEffect(() => {
    getMe().then((m) => {
      if (!m?.user) return;
      const meRec = { id: m.user.id, role: m.user.role };
      setMe(meRec);
      fetchConfig(meRec.role === "super_admin", meRec.id);
    });
  }, []);

  const openAddDialog = () => {
    setEditingName(null);
    setEditingId(null);
    const vendorId = maasProviderKey;
    const cfg = providerPresetConfig(vendorId);
    setFormVendorId(vendorId);
    setFormDisplayName(defaultProfileDisplayName(vendorId));
    setFormApiBase(cfg.apiBase);
    setFormApi(cfg.apiType);
    setFormAuthType(cfg.authType);
    setFormApiKey("");
    setFormModels(presetModelRows(vendorId));
    setModelTests({});
    setDialogOpen(true);
  };

  const openEditDialog = (provider: ProviderEntry) => {
    setEditingName(provider.name);
    setEditingId(provider.id);
    const vendorId = providerPresetKey(provider.vendorId);
    setFormVendorId(vendorId);
    setFormDisplayName(provider.displayName);
    setFormApiBase(provider.apiBase);
    setFormApi(provider.apiType);
    setFormAuthType(provider.authType || "bearer-token");
    setFormApiKey("");
    // Saved providers may have models persisted before we shipped the
    // full ModelEntry schema (no cost block, no input array). Layer
    // emptyModel() defaults under the saved data so the dialog always
    // has well-formed objects to edit.
    setFormModels(
      (provider.models || []).map((m) => {
        const base = emptyModel();
        return {
          ...base,
          ...m,
          cost: { ...base.cost, ...(m.cost || {}) },
          input: m.input && m.input.length > 0 ? [...m.input] : base.input,
        };
      }),
    );
    // Pre-mark every model in an editing session as "success" so the
    // user isn't forced to re-test every existing model just to change
    // a display name. Editing the model id, hitting Test, or removing /
    // re-adding rows will reset their status as expected.
    setModelTests(
      provider.models
        ? Object.fromEntries(
            provider.models.map((_m, idx) => [idx, { status: "success" as const }]),
          )
        : {},
    );
    setDialogOpen(true);
  };

  // Match onboard's handleProviderChange: pre-fill api base + api type from
  // the preset, keep provider name editable (auto-set to preset key, but
  // user can rename — e.g. "openai" → "production"), reset test status.
  // Preset switching is treated as "give me a clean slate for this
  // provider" — same way it overwrites apiBase/apiType, it also
  // refreshes the models list with the preset's known model IDs. Edit
  // mode (openEditDialog) loads stored models directly and never goes
  // through this path, so user-saved configurations are never clobbered.
  const handlePresetChange = (preset: string) => {
    const cfg = providerPresetConfig(preset);
    setFormVendorId(preset);
    setFormApiBase(cfg.apiBase);
    setFormApi(cfg.apiType);
    setFormAuthType(cfg.authType);
    setFormDisplayName(defaultProfileDisplayName(preset));
    setFormModels(presetModelRows(preset));
    setModelTests({});
  };

  // Test every configured model in turn. We hit one /chat/completions
  // (or /v1/messages) per model id so a typo in any single model surfaces
  // distinctly — a single "ping" with model="" can return 200 and still
  // leave a broken model id silently undetected.
  //
  // When editing an existing row, the user typically hasn't re-typed the
  // API key (the field is empty + masked-only displays), so we route the
  // test through the saved provider row server-side. If they DID type a
  // fresh key, we honor it and use the inline-test path so the new key
  // gets exercised before they save.
  const handleTestConnection = async () => {
    const targets = formModels
      .map((m, idx) => ({ idx, id: m.id.trim() }))
      .filter((t) => t.id);
    if (targets.length === 0) return;
    const editingRow = editingId
      ? providers.find((p) => p.id === editingId)
      : undefined;
    const useStoredKey = !!editingRow && !formApiKey.trim();
    setBatchTesting(true);
    setModelTests((prev) => {
      const next = { ...prev };
      for (const t of targets) next[t.idx] = { status: "testing" };
      return next;
    });
    await Promise.all(
      targets.map(async ({ idx, id }) => {
        try {
          const result = useStoredKey && editingRow
            ? await testStoredProvider(editingRow.id, id, {
                apiBase: formApiBase,
                apiType: formApiType,
                authType: formAuthType,
              })
            : await testProvider({
                vendorId: formVendorId,
                apiBase: formApiBase,
                apiKey: formApiKey,
                model: id,
                apiType: formApiType,
                authType: formAuthType,
              });
          setModelTests((prev) => ({
            ...prev,
            [idx]: result.ok
              ? { status: "success" }
              : { status: "error", error: result.error || "Connection failed" },
          }));
        } catch {
          setModelTests((prev) => ({
            ...prev,
            [idx]: { status: "error", error: "Connection failed" },
          }));
        }
      }),
    );
    setBatchTesting(false);
  };

  const handleAddModel = () => {
    setFormModels((prev) => [...prev, emptyModel()]);
  };

  const handleUpdateModel = (index: number, field: string, value: unknown) => {
    setFormModels((prev) => {
      const updated = [...prev];
      const m = { ...updated[index], cost: { ...updated[index].cost }, input: [...updated[index].input] };
      if (field === "id") m.id = value as string;
      else if (field === "name") m.name = value as string;
      else if (field === "reasoning") m.reasoning = value as boolean;
      else if (field === "contextWindow") m.contextWindow = Number(value) || 0;
      else if (field === "maxTokens") m.maxTokens = Number(value) || 0;
      updated[index] = m;
      return updated;
    });
    if (field === "id") {
      // Editing the model id invalidates the previous test result for
      // that row — clear the badge so a stale "connected" doesn't
      // mislead after a typo.
      setModelTests((prev) => {
        if (prev[index] === undefined) return prev;
        const { [index]: _drop, ...rest } = prev;
        void _drop;
        return rest;
      });
    }
  };

  const handleRemoveModel = (index: number) => {
    setFormModels((prev) => prev.filter((_, i) => i !== index));
    // Reindex modelTests: rows after the removed index shift down by 1.
    setModelTests((prev) => {
      const next: Record<number, ModelTestResult> = {};
      for (const [k, v] of Object.entries(prev)) {
        const i = Number(k);
        if (i === index) continue;
        next[i > index ? i - 1 : i] = v;
      }
      return next;
    });
  };

  const flashSaved = () => {
    setSaved(true);
    setTimeout(() => setSaved(false), 2000);
  };

  const handleSaveProvider = async () => {
    const cleanedModels = formModels.filter((m) => m.id.trim());
    const editingRow = editingId
      ? providers.find((p) => p.id === editingId)
      : undefined;

    setSaving(true);
    try {
      if (editingRow) {
        await updateProvider(editingRow.id, {
          apiBase: formApiBase,
          // Empty key on edit means "keep existing"; the backend treats
          // empty/masked-sentinel values as a no-op.
          apiKey: formApiKey || undefined,
          apiType: formApiType,
          authType: formAuthType,
          displayName: formDisplayName,
          models: cleanedModels,
        });
      } else {
        await createProvider({
          scope: writeScope,
          scopeId: writeScopeId,
          vendorId: formVendorId,
          displayName: formDisplayName || defaultProfileDisplayName(formVendorId),
          apiBase: formApiBase,
          apiKey: formApiKey,
          apiType: formApiType,
          authType: formAuthType,
          models: cleanedModels,
        });
      }
      flashSaved();
    } finally {
      setSaving(false);
    }
    setDialogOpen(false);
    await fetchConfig(isSuperAdmin, me?.id || "");
  };

  const handleDeleteProvider = async (row: ProviderEntry) => {
    setSaving(true);
    try {
      await deleteProvider(row.id);
      flashSaved();
    } finally {
      setSaving(false);
    }
    await fetchConfig(isSuperAdmin, me?.id || "");
  };

  // Save button at the top persists the default-model setting. An empty
  // value is a legitimate intent ("clear the default") — the backend's
  // `omitempty` on AgentDefaults.Model drops the key from the saved row
  // without disturbing sibling fields, so it's safe to send through.
  const handleSaveAll = async () => {
    setSaving(true);
    try {
      await updateConfig({ agents: { defaults: { model: model.trim() } } });
      flashSaved();
      await fetchConfig(isSuperAdmin, me?.id || "");
    } finally {
      setSaving(false);
    }
  };

  const handleDefaultModelChange = async (value: string) => {
    setModel(value);
    if (!value.trim()) return;
    setSaving(true);
    try {
      await updateConfig({ agents: { defaults: { model: value.trim() } } });
      flashSaved();
      // Refresh so Inheriting/Override badge reflects the new state.
      await fetchConfig(isSuperAdmin, me?.id || "");
    } finally {
      setSaving(false);
    }
  };

  // Clear the user-scope agents.defaults.model override so the agent
  // runtime falls back to the system default. Writing an empty string
  // just stores "" at user scope which still wins the merge — instead
  // we send a null/undefined which the backend treats as "delete row".
  const handleClearOverride = async () => {
    setSaving(true);
    try {
      await updateConfig({ agents: { defaults: { model: "" } } });
      flashSaved();
      await fetchConfig(isSuperAdmin, me?.id || "");
    } finally {
      setSaving(false);
    }
  };

  if (loading) {
    return (
      <div className="p-6 space-y-6 max-w-5xl mx-auto">
        <Skeleton className="h-10 w-48" />
        <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {[1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-48" />
          ))}
        </div>
      </div>
    );
  }

  return (
    <div className="p-6 space-y-6 max-w-5xl mx-auto">
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-2xl font-semibold tracking-tight">{t("models.title")}</h2>
          <p className="text-sm text-muted-foreground mt-1">
            {inAgentContext ? (
              <>
                Your model + providers for{" "}
                <strong>{agentName || "this agent"}</strong>. Your override wins
                over the agent&apos;s default.
              </>
            ) : (
              <>{t("models.subtitle")}</>
            )}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" onClick={openAddDialog}>
            <Plus className="h-4 w-4 mr-2" />
            {t("models.createProvider")}
          </Button>
          <Button
            onClick={handleSaveAll}
            disabled={saving}
            variant={saved ? "outline" : "default"}
            className={saved ? "border-emerald-500/30 text-emerald-600 dark:text-emerald-400" : ""}
          >
            {saved ? (
              <>
                <Check className="h-4 w-4 mr-2" />
                {t("common.saved")}
              </>
            ) : (
              saving ? t("common.saving") : t("common.save")
            )}
          </Button>
        </div>
      </div>

      {/* Default Model — for non-admin we surface inheritance state the
          same way the agent Models page does, so users can see what
          they'd get for free vs what they've overridden. Super_admin is
          the system source of truth, so the badges are noise for them.
          In agent context the inheritance chain becomes
          chatter-user → agent-scope → system, so we show the agent's
          model in the placeholder and caption when sharing is on. */}
      {(() => {
        const inheriting = !isSuperAdmin && !model.trim();
        const overridden = !isSuperAdmin && !inheriting;
        // What the runtime will actually use when the chatter has no
        // override. EnsureAgent picks agent-scope first (only when the
        // owner enabled sharing); otherwise it falls through to system.
        const effectiveFallback = inAgentContext && agentShares && agentScopeModel
          ? agentScopeModel
          : systemDefault;
        const effectiveFallbackLabel = effectiveFallback
          ? (() => {
              const { providerId, modelId } = parseModelRef(effectiveFallback);
              return providerSelectionLabel(providerId, modelId);
            })()
          : "";
        const fallbackSource = inAgentContext && agentShares && agentScopeModel
          ? "agent"
          : "system";
        return (
      <div className="rounded-lg border border-border bg-card p-5">
        <div className="flex items-center justify-between gap-2 mb-3">
          <div className="flex items-center gap-2">
            <Cpu className="h-4 w-4 text-primary" />
            <h3 className="font-medium">
              {inAgentContext ? t("models.activeModel") : t("models.defaultModel")}
            </h3>
            {!isSuperAdmin && (inheriting ? (
              <Badge variant="outline" className="text-[10px]">{t("models.inheriting")}</Badge>
            ) : (
              <Badge className="bg-primary/10 text-primary hover:bg-primary/10 text-[10px]">{t("models.override")}</Badge>
            ))}
          </div>
          {overridden && (
            <Button
              variant="ghost"
              size="sm"
              className="h-7 text-xs"
              onClick={handleClearOverride}
              disabled={saving}
            >
              {t("models.clearOverride")}
            </Button>
          )}
        </div>
        {allModelOptions.length > 0 ? (
          <Select value={inheriting ? "" : model} onValueChange={(v: string | null) => v && handleDefaultModelChange(v)}>
            <SelectTrigger className="font-mono text-sm max-w-md">
              <SelectValue>
                {inheriting
                  ? `Inherit (${effectiveFallbackLabel || "no default"})`
                  : currentModelLabel}
              </SelectValue>
            </SelectTrigger>
            {/* Default `w-(--anchor-width)` locks the popup to the
                trigger's max-w-md. Long ids like
                openrouter/xiaomi/mimo-v2-flash get clipped. Let it grow
                to fit content instead, while still staying at least as
                wide as the trigger. */}
            <SelectContent className="!w-auto !min-w-[var(--anchor-width)] !overflow-x-visible">
              {allModelOptions.map((opt) => (
                <SelectItem key={opt.value} value={opt.value}>
                  <span className="text-sm whitespace-nowrap">{opt.label}</span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <Input
            value={inheriting ? "" : model}
            onChange={(e) => setModel(e.target.value)}
            placeholder={inheriting ? (effectiveFallbackLabel ? `Inherit (${effectiveFallbackLabel})` : "e.g. openai/gpt-4o") : "e.g. openai/gpt-4o"}
            className="font-mono text-sm max-w-md"
          />
        )}
        <p className="text-xs text-muted-foreground mt-2">
          {isSuperAdmin ? (
            <>Used by agents unless overridden in agent config.</>
          ) : inheriting ? (
            <>
              {fallbackSource === "agent" ? (
                <>
                  <strong>{agentName || "This agent"}</strong> uses{" "}
                  <code className="text-[11px]">{effectiveFallbackLabel}</code> (inherited
                  from the agent). Pick a model above to override it just for you.
                </>
              ) : (
                <>
                  Using system default
                  {effectiveFallback ? (
                    <>: <code className="text-[11px]">{effectiveFallbackLabel}</code></>
                  ) : (
                    <> (none configured)</>
                  )}
                  . Pick a model above to override
                  {inAgentContext ? <> for this agent.</> : <> for your agents only.</>}
                </>
              )}
            </>
          ) : (
            <>
              Override applies to your agents.
              Format <code className="text-[11px]">provider/modelId</code>.
            </>
          )}
        </p>
      </div>
        );
      })()}

      {/* Providers Grid */}
      {providers.length === 0 ? (
        <div className="rounded-lg border border-border bg-card">
          <div className="flex flex-col items-center justify-center py-16">
            <div className="flex h-14 w-14 items-center justify-center rounded-2xl bg-blue-500/10 mb-4">
              <Brain className="h-7 w-7 text-blue-500" />
            </div>
            <p className="text-sm text-muted-foreground mb-1">{t("models.noModels")}</p>
            <p className="text-xs text-muted-foreground/60 mb-4">
              {t("models.noModelsSubtitle")}
            </p>
            <Button variant="outline" size="sm" onClick={openAddDialog}>
              <Plus className="h-4 w-4 mr-2" />
              {t("models.createProvider")}
            </Button>
          </div>
        </div>
      ) : (
        <div className="rounded-lg border border-border bg-card overflow-hidden">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("models.providerName")}</TableHead>
                <TableHead>{t("models.apiBase")}</TableHead>
                <TableHead>{t("models.apiKey")}</TableHead>
                <TableHead>{t("models.modelIds")}</TableHead>
                <TableHead>Source</TableHead>
                <TableHead className="text-right">{t("common.actions")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {providers.map((provider) => {
                // A row is editable if it's at the caller's own scope.
                // For super_admin that's "system"; for everyone else
                // it's "user". "agent" rows surfaced for a chatter on
                // a shared agent are always read-only (owner owns them).
                const editable = isSuperAdmin
                  ? provider.scope === "system"
                  : provider.scope === "user";
                const sourceLabel =
                  provider.scope === "agent"
                    ? t("models.sourceInheritedFromAgent")
                    : editable
                      ? t("models.sourceOwn")
                      : t("models.sourceInherited");
                const sourceTitle =
                  provider.scope === "agent"
                    ? "Configured on this agent by its owner — shared with chatters."
                    : editable
                      ? ""
                      : "Configured by an admin and shared with all users.";
                return (
                <TableRow key={`${provider.scope}:${provider.id}`}>
                  <TableCell className="font-medium">
                    <div>{provider.displayName}</div>
                    <div className="text-xs text-muted-foreground">{provider.vendorDisplayName}</div>
                  </TableCell>
                  <TableCell>
                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">
                      {provider.apiBase || "—"}
                    </code>
                  </TableCell>
                  <TableCell>
                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">
                      {provider.maskedKey || "—"}
                    </code>
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {provider.models.length}
                  </TableCell>
                  <TableCell>
                    {editable ? (
                      <Badge
                        variant="outline"
                        className="bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 border-emerald-500/20"
                      >
                        {sourceLabel}
                      </Badge>
                    ) : (
                      <Badge variant="outline" className="text-muted-foreground" title={sourceTitle}>
                        {sourceLabel}
                      </Badge>
                    )}
                  </TableCell>
                  <TableCell className="text-right">
                    <div className="flex justify-end gap-1">
                      <Button
                        size="icon"
                        variant="ghost"
                        onClick={() => openEditDialog(provider)}
                        title={editable ? t("common.edit") : t("models.readOnly")}
                        disabled={!editable}
                      >
                        <Pencil className="size-4" />
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        className="text-destructive hover:text-destructive"
                        onClick={() => handleDeleteProvider(provider)}
                        title={editable ? t("common.delete") : t("models.readOnly")}
                        disabled={!editable}
                      >
                        <Trash2 className="size-4" />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              );})}
            </TableBody>
          </Table>
        </div>
      )}

      {/* Add/Edit Provider Dialog */}
      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="sm:max-w-2xl max-h-[85vh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>
              {editingName ? t("models.editProvider") : t("models.createProvider")}
            </DialogTitle>
            <DialogDescription>
              {t("models.providerDialogDesc")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4 py-2">
            {/* Profile display name + vendor, shown in the preferred order. */}
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label>{t("models.providerName")}</Label>
                <Input
                  value={formDisplayName}
                  onChange={(e) => setFormDisplayName(e.target.value)}
                  placeholder="编程专用"
                  className="text-sm"
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t("models.providerLabel")}</Label>
                <Select
                  value={formVendorId}
                  onValueChange={(v: string | null) => v && handlePresetChange(v)}
                  disabled={!!editingName}
                >
                  <SelectTrigger className="w-full">
                    <SelectValue>
                      {(v: unknown) => PROVIDER_LABELS[v as string] ?? (v as string) ?? ""}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {(allowedVendors.length > 0 ? allowedVendors.map((v) => v.id) : Object.keys(PROVIDER_PRESETS)).map((p) => (
                      <SelectItem key={p} value={p}>
                        {allowedVendors.find((v) => v.id === p)?.displayName || PROVIDER_LABELS[p] || p}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>

            <div className="space-y-1.5">
              <Label>{t("models.apiBaseUrlLabel")}</Label>
              <Input
                value={formApiBase}
                onChange={(e) => setFormApiBase(e.target.value)}
                placeholder="https://api.openai.com/v1"
                className="font-mono text-sm"
                readOnly={formUsesLockedTransport}
              />
            </div>

            {/* API Key — on edit we never receive the unmasked key from
                the server, so show the masked key as the placeholder so
                the operator can see one is configured. Leave the value
                empty so they can type a replacement; Test connection
                falls back to the stored key when the field is blank. */}
            <div className="space-y-1.5">
              <Label>{t("models.apiKey")}</Label>
              <Input
                type={editingName && !formApiKey ? "text" : "password"}
                value={formApiKey}
                onChange={(e) => setFormApiKey(e.target.value)}
                placeholder={
                  editingName
                    ? (() => {
                        const row = providers.find((p) => p.id === editingId);
                        return row?.maskedKey || "Enter API Key";
                      })()
                    : "Enter API Key"
                }
                className="font-mono text-sm placeholder:text-muted-foreground/70"
              />
              {editingName && (
                <p className="text-[11px] text-muted-foreground/60">
                  {t("models.apiKeyEditHint")}
                </p>
              )}
            </div>

            {!formUsesLockedTransport && (
              <div className="grid gap-3 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label>{t("models.apiTypeLabel")}</Label>
                  <Select value={formApiType} onValueChange={(v: string | null) => v && setFormApi(v)}>
                    <SelectTrigger className="w-full">
                      <SelectValue>
                        {(v: unknown) => API_TYPE_LABELS[v as string] ?? (v as string) ?? ""}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="openai-chat">{API_TYPE_LABELS["openai-chat"]}</SelectItem>
                      <SelectItem value="anthropic-messages">{API_TYPE_LABELS["anthropic-messages"]}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-1.5">
                  <Label>{t("models.authTypeLabel")}</Label>
                  <Select value={formAuthType} onValueChange={(v: string | null) => v && setFormAuthType(v)}>
                    <SelectTrigger className="w-full">
                      <SelectValue>
                        {(v: unknown) => AUTH_TYPE_LABELS[v as string] ?? (v as string) ?? ""}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="bearer-token">{AUTH_TYPE_LABELS["bearer-token"]}</SelectItem>
                      <SelectItem value="api-key">{AUTH_TYPE_LABELS["api-key"]}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>
            )}

            {/* Models Section */}
            <div className="space-y-3 pt-2 border-t border-border">
              <div className="flex items-center justify-between">
                <Label className="text-base">{t("models.modelsSection")}</Label>
                <Button variant="outline" size="sm" onClick={handleAddModel}>
                  <Plus className="h-3 w-3 mr-1.5" />
                  {t("models.addModel")}
                </Button>
              </div>

              {formModels.length === 0 && (
                <p className="text-sm text-muted-foreground/60 text-center py-4">
                  {t("models.noModelsInDialog")}
                </p>
              )}

              {formModels.map((m, idx) => {
                const tr = modelTests[idx];
                return (
                <div key={idx} className="rounded-lg border border-border bg-muted/30 p-4 space-y-3">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2 min-w-0">
                      <span className="text-sm font-medium text-muted-foreground">
                        {t("models.modelRow")} {idx + 1}
                      </span>
                      {tr?.status === "testing" && (
                        <Badge variant="outline" className="text-[10px]">
                          <Loader2 className="mr-1 size-3 animate-spin" /> {t("models.testingBadge")}
                        </Badge>
                      )}
                      {tr?.status === "success" && (
                        <Badge className="bg-emerald-500/15 text-emerald-700 hover:bg-emerald-500/15 text-[10px]">
                          <Check className="mr-1 size-3" /> {t("models.connectedBadge")}
                        </Badge>
                      )}
                      {tr?.status === "error" && (
                        <Badge variant="outline" className="border-destructive/40 text-destructive text-[10px]" title={tr.error}>
                          {t("models.failedBadge")}
                        </Badge>
                      )}
                    </div>
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-7 text-xs text-destructive hover:text-destructive"
                      onClick={() => handleRemoveModel(idx)}
                    >
                      <Trash2 className="h-3 w-3 mr-1" />
                      {t("models.removeModel")}
                    </Button>
                  </div>
                  <div className="grid grid-cols-2 gap-3">
                    <div className="space-y-1">
                      <Label className="text-xs">{t("models.modelIdLabel")}</Label>
                      <Input
                        value={m.id}
                        onChange={(e) => handleUpdateModel(idx, "id", e.target.value)}
                        placeholder="e.g. gpt-4o"
                        className="font-mono text-xs h-8"
                      />
                    </div>
                    <div className="space-y-1">
                      <Label className="text-xs">{t("models.displayName")}</Label>
                      <Input
                        value={m.name}
                        onChange={(e) => handleUpdateModel(idx, "name", e.target.value)}
                        placeholder="e.g. GPT-4o"
                        className="text-xs h-8"
                      />
                    </div>
                  </div>
                </div>
                );
              })}

              {/* Test connection runs against every configured model so
                  a typo in any single model id is surfaced per-row, not
                  hidden behind a single green pass/fail. Always visible
                  — Add/Update is gated on every model passing. */}
              <div className="flex flex-col gap-2 pt-2">
                <div className="flex items-center gap-3">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={handleTestConnection}
                    disabled={
                      batchTesting ||
                      (!formUsesBuiltInApiBase && !formApiBase) ||
                      cleanModelRows.length === 0
                    }
                  >
                    {batchTesting ? (
                      <>
                        <Loader2 className="mr-1 size-4 animate-spin" /> {t("models.testing")}
                      </>
                    ) : (
                      t("models.testConnection")
                    )}
                  </Button>
                  <span className="text-xs text-muted-foreground">
                    {cleanModelRows.length === 0
                      ? t("models.testHintNoModels")
                      : t("models.testHintHasModels")}
                  </span>
                </div>
                {Object.values(modelTests).some((tr2) => tr2.status === "error") && (
                  <ul className="space-y-0.5">
                    {formModels.map((m, idx) => {
                      const tr = modelTests[idx];
                      if (!tr || tr.status !== "error" || !m.id.trim()) return null;
                      return (
                        <li key={idx} className="text-xs text-destructive break-all">
                          <code className="font-mono">{m.id}</code>: {tr.error}
                        </li>
                      );
                    })}
                  </ul>
                )}
              </div>
            </div>
          </div>
          <DialogFooter className="flex flex-col gap-2 sm:flex-row sm:items-center">
            {!allModelsPassed && (
              <span className="text-xs text-muted-foreground sm:mr-auto">
                {t("models.testGateHint")}
              </span>
            )}
            <Button variant="outline" onClick={() => setDialogOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button
              onClick={handleSaveProvider}
              disabled={saving || !allModelsPassed}
            >
              {editingName ? t("models.update") : t("models.addModel")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
