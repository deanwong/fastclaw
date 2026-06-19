/**
 * api/core.ts — Foundation: apiFetch, setAuthToken, getAuthToken.
 * All other domain modules import apiFetch from here.
 */
import { apiURL } from "@/lib/base-path";

// Auth token for cloud mode. Set via setAuthToken() on login; empty in
// local / cookie-only mode.
let authToken = "";

export function setAuthToken(token: string) {
  authToken = token;
  if (typeof window !== "undefined") {
    if (token) {
      localStorage.setItem("fastclaw_token", token);
    } else {
      localStorage.removeItem("fastclaw_token");
    }
  }
}

export function getAuthToken(): string {
  if (!authToken && typeof window !== "undefined") {
    authToken = localStorage.getItem("fastclaw_token") || "";
  }
  return authToken;
}

/**
 * apiFetch — authenticated fetch wrapper.
 *
 * - Injects Authorization: Bearer when a token is set.
 * - Always includes same-origin credentials (session cookie).
 * - Mirrors `?actAs=<userId>` from the page URL into every request so
 *   super_admin views of another user's resources work transparently.
 * - Throws an Error (with `.status` + `.response` attached) on non-2xx
 *   so callers don't silently swallow HTTP errors.
 */
export async function apiFetch(
  url: string,
  init?: RequestInit,
): Promise<Response> {
  const token = getAuthToken();
  const headers: Record<string, string> = {
    ...((init?.headers as Record<string, string>) || {}),
  };
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }
  if (typeof window !== "undefined") {
    const pageActAs = new URLSearchParams(window.location.search).get("actAs");
    if (pageActAs && !/[?&]actAs=/.test(url)) {
      url +=
        (url.includes("?") ? "&" : "?") +
        "actAs=" +
        encodeURIComponent(pageActAs);
    }
  }
  const res = await fetch(apiURL(url), {
    credentials: "same-origin",
    ...init,
    headers,
  });
  if (!res.ok) {
    let errMsg = `API error ${res.status}: ${res.statusText}`;
    try {
      const cloned = res.clone();
      const data = await cloned.json();
      if (data?.error) errMsg = String(data.error);
      else if (data?.message) errMsg = String(data.message);
    } catch {
      /* non-JSON body — keep status fallback */
    }
    const err = Object.assign(new Error(errMsg), {
      status: res.status,
      response: res,
    });
    throw err;
  }
  return res;
}
