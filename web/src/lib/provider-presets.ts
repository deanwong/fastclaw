import type { ConfigResponse } from "@/api/config";

export interface ProviderPreset {
  apiBase: string;
  apiType: string;
  authType: string;
  models: string[];
  builtInApiBase?: boolean;
  lockedTransport?: boolean;
}

export const PROVIDER_PRESETS: Record<string, ProviderPreset> = {
  maas: { apiBase: "", apiType: "openai-chat", authType: "bearer-token", models: [], builtInApiBase: true, lockedTransport: true },
  openai: { apiBase: "https://api.openai.com/v1", apiType: "openai-chat", authType: "bearer-token", models: ["gpt-5.5"] },
  openrouter: { apiBase: "https://openrouter.ai/api/v1", apiType: "openai-chat", authType: "bearer-token", models: [] },
  anthropic: { apiBase: "https://api.anthropic.com", apiType: "anthropic-messages", authType: "api-key", models: ["claude-opus-4-7", "claude-sonnet-4-7", "claude-haiku-4-5"] },
  deepseek: { apiBase: "https://api.deepseek.com", apiType: "openai-chat", authType: "bearer-token", models: ["deepseek-v4-pro", "deepseek-v4-flash"] },
  ollama: { apiBase: "http://localhost:11434/v1", apiType: "openai-chat", authType: "bearer-token", models: [] },
  custom: { apiBase: "", apiType: "openai-chat", authType: "bearer-token", models: [] },
};

export const PROVIDER_LABELS: Record<string, string> = {
  maas: "TalentsView",
  openai: "OpenAI",
  openrouter: "OpenRouter",
  anthropic: "Anthropic",
  deepseek: "DeepSeek",
  ollama: "Ollama",
  custom: "Custom",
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
  return Object.keys(PROVIDER_PRESETS).find((key) => normalizeProviderKey(key) === normalized) || "custom";
}

export function providerPresetConfig(preset: string): ProviderPreset {
  return PROVIDER_PRESETS[providerPresetKey(preset)] || PROVIDER_PRESETS.custom;
}

export function presetModelIds(preset: string): string[] {
  return providerPresetConfig(preset).models;
}

function isLockedPresetName(name: string, flag: "builtInApiBase" | "lockedTransport"): boolean {
  const preset = providerPresetKey(name);
  return preset !== "custom" && !!PROVIDER_PRESETS[preset]?.[flag];
}

export function usesBuiltInApiBase(preset: string, name: string): boolean {
  return !!providerPresetConfig(preset).builtInApiBase || isLockedPresetName(name, "builtInApiBase");
}

export function usesLockedTransport(preset: string, name: string): boolean {
  return !!providerPresetConfig(preset).lockedTransport || isLockedPresetName(name, "lockedTransport");
}

export function providerDisplayName(name: string): string {
  const preset = providerPresetKey(name);
  if (preset !== "custom" || normalizeProviderKey(name) === "custom") {
    return PROVIDER_LABELS[preset] ?? name;
  }
  return name;
}

export function providerNameForSave(preset: string, rawName: string): string {
  const name = rawName.trim();
  const namedPreset = providerPresetKey(name);
  if (namedPreset !== "custom" && normalizeProviderKey(namedPreset) === normalizeProviderKey(name)) {
    return namedPreset;
  }
  const selectedPreset = providerPresetKey(preset);
  if (usesLockedTransport(selectedPreset, name) && selectedPreset !== "custom") {
    return selectedPreset;
  }
  return name.toLowerCase().replace(/\s+/g, "-");
}

export function applyMaaSPreset(meta?: NonNullable<ConfigResponse["meta"]>["maasProvider"]): string {
  const key = meta?.key || "maas";
  if (key !== "maas") {
    delete PROVIDER_PRESETS.maas;
    delete PROVIDER_LABELS.maas;
  }
  PROVIDER_PRESETS[key] = {
    apiBase: meta?.apiBase || "",
    apiType: meta?.apiType || "openai-chat",
    authType: meta?.authType || "bearer-token",
    models: [],
    builtInApiBase: true,
    lockedTransport: true,
  };
  PROVIDER_LABELS[key] = meta?.label || "泰为 MaaS";
  return key;
}
