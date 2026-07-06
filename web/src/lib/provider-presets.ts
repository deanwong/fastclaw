import type { ConfigResponse, ModelEntry } from "@/api/config";

export interface ProviderPreset {
  apiBase: string;
  apiType: string;
  authType: string;
  models: string[];
  builtInApiBase?: boolean;
  lockedTransport?: boolean;
}

export const PROVIDER_PRESETS: Record<string, ProviderPreset> = {
  TalentsView: { apiBase: "", apiType: "openai-chat", authType: "bearer-token", models: [], builtInApiBase: true, lockedTransport: true },
  OpenAI: { apiBase: "https://api.openai.com/v1", apiType: "openai-chat", authType: "bearer-token", models: ["gpt-5.5"] },
  OpenRouter: { apiBase: "https://openrouter.ai/api/v1", apiType: "openai-chat", authType: "bearer-token", models: [] },
  Anthropic: { apiBase: "https://api.anthropic.com", apiType: "anthropic-messages", authType: "api-key", models: ["claude-opus-4-7", "claude-sonnet-4-7", "claude-haiku-4-5"] },
  DeepSeek: { apiBase: "https://api.deepseek.com", apiType: "openai-chat", authType: "bearer-token", models: ["deepseek-v4-pro", "deepseek-v4-flash"] },
  Ollama: { apiBase: "http://localhost:11434/v1", apiType: "openai-chat", authType: "bearer-token", models: [] },
  Mistral: { apiBase: "https://api.mistral.ai/v1", apiType: "openai-chat", authType: "bearer-token", models: [] },
  Groq: { apiBase: "https://api.groq.com/openai/v1", apiType: "openai-chat", authType: "bearer-token", models: [] },
  Custom: { apiBase: "", apiType: "openai-chat", authType: "bearer-token", models: [] },
};

// Fallback context window (tokens) used when a model id isn't in
// MODEL_CONTEXT_WINDOWS. Mirrors config.DefaultContextWindow on the backend.
export const DEFAULT_CONTEXT_WINDOW = 200000;

// Known per-model context windows (tokens). Keyed by the exact model id used
// in the preset lists above. This is the source of truth the "add model"
// dialog prefills from, so a preset model lands with its real window instead
// of a generic default that would skew the context-usage meter. Only add an
// entry when the value is verified against the provider's docs — an unlisted
// model falls back to DEFAULT_CONTEXT_WINDOW and stays user-editable, which
// is safer than asserting a wrong denominator.
export const MODEL_CONTEXT_WINDOWS: Record<string, number> = {
  "deepseek-v4-pro": 1000000,
  "deepseek-v4-flash": 1000000,
};

export function modelContextWindow(modelId: string): number {
  return MODEL_CONTEXT_WINDOWS[modelId] ?? DEFAULT_CONTEXT_WINDOW;
}

export const PROVIDER_LABELS: Record<string, string> = {
  TalentsView: "TalentsView",
  OpenAI: "OpenAI",
  OpenRouter: "OpenRouter",
  Anthropic: "Anthropic",
  DeepSeek: "DeepSeek",
  Ollama: "Ollama",
  Mistral: "Mistral",
  Groq: "Groq",
  Custom: "Custom",
};

export const API_TYPE_LABELS: Record<string, string> = {
  "openai-chat": "OpenAI Chat Completions",
  "anthropic-messages": "Anthropic Messages",
};

export const AUTH_TYPE_LABELS: Record<string, string> = {
  "bearer-token": "Bearer Token",
  "api-key": "API Key Header",
};

function normalizeProviderKey(value: string): string {
  return value.trim().toLowerCase();
}

export function providerPresetKey(name: string): string {
  const normalized = normalizeProviderKey(name);
  return Object.keys(PROVIDER_PRESETS).find((key) => normalizeProviderKey(key) === normalized) || "Custom";
}

export function providerPresetConfig(vendorId: string): ProviderPreset {
  return PROVIDER_PRESETS[providerPresetKey(vendorId)] || PROVIDER_PRESETS.Custom;
}

export function presetModelIds(vendorId: string): string[] {
  return providerPresetConfig(vendorId).models;
}

export function usesBuiltInApiBase(vendorId: string): boolean {
  return !!providerPresetConfig(vendorId).builtInApiBase;
}

export function usesLockedTransport(vendorId: string): boolean {
  return !!providerPresetConfig(vendorId).lockedTransport;
}

export function providerDisplayName(name: string): string {
  return PROVIDER_LABELS[providerPresetKey(name)] ?? name;
}

export function vendorDisplayName(vendorId: string, fallback?: string): string {
  return fallback || PROVIDER_LABELS[providerPresetKey(vendorId)] || vendorId;
}

export function defaultProfileDisplayName(vendorId: string, fallback?: string): string {
  return vendorDisplayName(vendorId, fallback);
}

export interface ProviderModelOptionSource {
  name: string;
  displayName: string;
  vendorId: string;
  vendorDisplayName?: string;
  models?: ModelEntry[];
}

export function buildProviderModelOptions(
  providers: ProviderModelOptionSource[],
): Array<{ value: string; label: string }> {
  const seen = new Set<string>();
  const out: Array<{ value: string; label: string }> = [];
  for (const provider of providers) {
    for (const model of provider.models || []) {
      const modelId = model.id?.trim();
      if (!modelId) continue;
      const value = `${provider.name}/${modelId}`;
      if (seen.has(value)) continue;
      seen.add(value);
      const vendorLabel =
        provider.vendorDisplayName || vendorDisplayName(provider.vendorId, provider.vendorId);
      const profileLabel = provider.displayName || provider.name;
      const modelLabel = model.name || modelId;
      out.push({ value, label: `${vendorLabel} / ${profileLabel} / ${modelLabel}` });
    }
  }
  return out;
}

export function applyMaaSPreset(meta?: NonNullable<ConfigResponse["meta"]>["maasProvider"]): string {
  const key = meta?.key || "TalentsView";
  PROVIDER_PRESETS[key] = {
    apiBase: meta?.apiBase || "",
    apiType: meta?.apiType || "openai-chat",
    authType: meta?.authType || "bearer-token",
    models: [],
    builtInApiBase: true,
    lockedTransport: true,
  };
  PROVIDER_LABELS[key] = meta?.label || "TalentsView";
  return key;
}
