"use client";

import { useEffect, useState, useCallback } from "react";
import {
  getConfig,
  listProviders,
  createProvider,
  updateProvider,
  deleteProvider,
  type ProviderRow,
  type ScopeName,
} from "@/lib/api";
import { ScopePicker } from "@/components/scope-picker";
import { PROVIDER_LABELS, PROVIDER_PRESETS, providerPresetConfig } from "@/lib/provider-presets";

export default function ProvidersPage() {
  const [scope, setScope] = useState<ScopeName>("system");
  const [scopeId, setScopeId] = useState<string>("");
  const [rows, setRows] = useState<ProviderRow[]>([]);
  const [error, setError] = useState("");
  const [allowedVendors, setAllowedVendors] = useState<Array<{ id: string; displayName: string }>>([]);
  const [draft, setDraft] = useState({
    vendorId: "TalentsView",
    displayName: "",
    apiBase: "",
    apiKey: "",
    apiType: "openai-chat",
    authType: "bearer-token",
  });
  const vendorOptions = allowedVendors.length > 0
    ? allowedVendors
    : Object.keys(PROVIDER_PRESETS).map((id) => ({ id, displayName: PROVIDER_LABELS[id] || id }));

  const refresh = useCallback(async () => {
    setError("");
    const [r, cfg] = await Promise.all([
      listProviders(scope, scopeId),
      getConfig().catch(() => null),
    ]);
    if (r.providers) setRows(r.providers);
    if (r.error) setError(r.error);
    const vendors = cfg?.meta?.providerVendors || [];
    setAllowedVendors(vendors);
    if (vendors.length > 0) {
      setDraft((prev) => {
        if (vendors.some((v) => v.id === prev.vendorId)) return prev;
        const vendorId = vendors[0].id;
        const preset = providerPresetConfig(vendorId);
        return {
          ...prev,
          vendorId,
          apiBase: preset.apiBase,
          apiType: preset.apiType,
          authType: preset.authType,
        };
      });
    }
  }, [scope, scopeId]);

  useEffect(() => {
    if (scope !== "system" && !scopeId) return;
    const timer = window.setTimeout(() => {
      refresh();
    }, 0);
    return () => window.clearTimeout(timer);
  }, [scope, scopeId, refresh]);

  async function handleCreate(e: React.FormEvent) {
    e.preventDefault();
    setError("");
    const res = await createProvider({ scope, scopeId, ...draft });
    if (res.error) {
      setError(res.error);
      return;
    }
    const vendorId = vendorOptions[0]?.id || "TalentsView";
    const preset = providerPresetConfig(vendorId);
    setDraft({ vendorId, displayName: "", apiBase: preset.apiBase, apiKey: "", apiType: preset.apiType, authType: preset.authType });
    refresh();
  }

  async function handleEdit(row: ProviderRow, patch: Partial<ProviderRow>) {
    const res = await updateProvider(row.id, patch);
    if (res.error) setError(res.error);
    refresh();
  }

  async function handleDelete(row: ProviderRow) {
    if (!confirm(`Delete provider ${row.displayName || row.name} at ${row.scope}/${row.scopeId || "(global)"}?`)) return;
    const res = await deleteProvider(row.id);
    if (res.error) setError(res.error);
    refresh();
  }

  return (
    <div className="p-8 text-zinc-100">
      <h1 className="mb-2 text-2xl font-bold">LLM Providers</h1>
      <p className="mb-6 text-sm text-zinc-500">
        System-level providers are shared with every user; user-level providers shadow system entries with the same name; agent-level providers shadow both.
      </p>

      <div className="mb-6">
        <ScopePicker scope={scope} scopeId={scopeId} onChange={(s, id) => { setScope(s); setScopeId(id); }} />
      </div>

      <form onSubmit={handleCreate} className="mb-6 space-y-3 rounded-lg border border-zinc-800 bg-zinc-900 p-4">
        <h2 className="font-semibold">Add provider</h2>
        <div className="grid grid-cols-2 gap-3">
          <input value={draft.displayName} onChange={(e) => setDraft({ ...draft, displayName: e.target.value })} placeholder="配置名称（可选）" className="rounded border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm" />
          <select
            value={draft.vendorId}
            onChange={(e) => {
              const vendorId = e.target.value;
              const preset = providerPresetConfig(vendorId);
              setDraft({ ...draft, vendorId, apiBase: preset.apiBase, apiType: preset.apiType, authType: preset.authType });
            }}
            className="rounded border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm"
          >
            {vendorOptions.map((vendor) => (
              <option key={vendor.id} value={vendor.id}>{vendor.displayName}</option>
            ))}
          </select>
          <input value={draft.apiBase} onChange={(e) => setDraft({ ...draft, apiBase: e.target.value })} placeholder="API base URL" className="rounded border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm" />
        </div>
        <input type="password" value={draft.apiKey} onChange={(e) => setDraft({ ...draft, apiKey: e.target.value })} placeholder="API key" className="w-full rounded border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm" />
        <div className="grid grid-cols-2 gap-3">
          <select value={draft.apiType} onChange={(e) => setDraft({ ...draft, apiType: e.target.value })} className="rounded border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm">
            <option value="openai-chat">openai-chat</option>
            <option value="anthropic-messages">anthropic-messages</option>
          </select>
          <select value={draft.authType} onChange={(e) => setDraft({ ...draft, authType: e.target.value })} className="rounded border border-zinc-700 bg-zinc-950 px-3 py-2 text-sm">
            <option value="bearer-token">Bearer Token</option>
            <option value="api-key">API Key Header</option>
          </select>
        </div>
        <button type="submit" className="rounded bg-violet-600 px-4 py-2 text-sm">Save</button>
      </form>

      {error && <p className="mb-4 text-sm text-red-400">{error}</p>}

      <table className="w-full text-sm">
        <thead className="text-left text-zinc-400">
          <tr>
            <th className="py-2">Provider</th>
            <th>API Base</th>
            <th>Key</th>
            <th>Type</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.id} className="border-t border-zinc-800">
              <td className="py-3 font-medium">
                <div>{row.vendorDisplayName || row.vendorId}</div>
                <div className="text-xs text-zinc-500">{row.displayName || row.name}</div>
              </td>
              <td>
                <input
                  defaultValue={row.apiBase}
                  onBlur={(e) => e.target.value !== row.apiBase && handleEdit(row, { apiBase: e.target.value })}
                  className="w-full rounded border border-zinc-700 bg-zinc-950 px-2 py-1 text-xs"
                />
              </td>
              <td>
                <input
                  type="password"
                  placeholder={row.apiKey || "****"}
                  onBlur={(e) => e.target.value && handleEdit(row, { apiKey: e.target.value })}
                  className="w-full rounded border border-zinc-700 bg-zinc-950 px-2 py-1 text-xs"
                />
              </td>
              <td className="text-xs text-zinc-500">{row.apiType}</td>
              <td className="text-right">
                <button onClick={() => handleDelete(row)} className="text-xs text-red-400 hover:underline">delete</button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
