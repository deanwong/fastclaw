/**
 * api/auth.ts — Authentication & registration.
 */
import { apiURL } from "@/lib/base-path";
import { apiFetch, setAuthToken } from "./core";

export interface RegisterRequest {
  username: string;
  email: string;
  password: string;
  displayName?: string;
}

export interface MeResponse {
  ok: boolean;
  user?: {
    id: string;
    username: string;
    email: string;
    role: string;
    authSource?: string;
    displayName?: string;
    avatarUrl?: string;
    status: string;
    /** -1 = unlimited, 0 = no self-creation, N>0 = up to N owned agents */
    agentQuota?: number;
  };
  authMethod?: string;
  authSource?: string;
  managedByGateway?: boolean;
  actAsUserId?: string;
  readOnly?: boolean;
  /** 'self-hosted' (default) or 'hosted' */
  deployMode?: "self-hosted" | "hosted";
  error?: string;
}

export interface OnboardRequest {
  username: string;
  email: string;
  password: string;
  displayName?: string;
  provider?: string;
  apiBase?: string;
  apiKey?: string;
  apiType?: string;
  authType?: string;
  model?: string;
  agentName?: string;
  sandboxEnabled?: boolean;
  sandboxBackend?: string;
  sandboxImage?: string;
  sandboxE2BKey?: string;
  sandboxBoxliteUrl?: string;
  sandboxBoxliteClientId?: string;
  sandboxBoxliteKey?: string;
  sandboxBoxlitePrefix?: string;
}

export async function register(req: RegisterRequest): Promise<MeResponse> {
  const res = await fetch(apiURL("/api/register"), {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function getRegistration(): Promise<{ open: boolean }> {
  const res = await apiFetch("/api/admin/registration");
  return res.json();
}

export async function setRegistration(
  open: boolean,
): Promise<{ open: boolean }> {
  const res = await apiFetch("/api/admin/registration", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ open }),
  });
  return res.json();
}

export async function login(
  loginField: string,
  password: string,
): Promise<MeResponse> {
  const res = await fetch(apiURL("/api/login"), {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ login: loginField, password }),
  });
  return res.json();
}

export async function logout(): Promise<void> {
  await apiFetch("/api/logout", { method: "POST" });
  setAuthToken("");
}

export async function getMe(): Promise<MeResponse> {
  const res = await apiFetch("/api/me");
  return res.json();
}

export async function updateMe(req: {
  displayName: string;
  avatarUrl: string;
}) {
  const res = await apiFetch("/api/me", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function changeMyPassword(req: {
  oldPassword: string;
  newPassword: string;
}) {
  const res = await apiFetch("/api/me/password", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}

export async function onboard(
  req: OnboardRequest,
): Promise<{ ok: boolean; error?: string }> {
  const res = await fetch(apiURL("/api/onboard"), {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  return res.json();
}
