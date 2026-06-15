export const basePath = normalizeBasePath(process.env.NEXT_PUBLIC_FASTCLAW_BASE_PATH);

function normalizeBasePath(raw?: string): string {
  const trimmed = (raw || "").trim();
  if (!trimmed || trimmed === "/") return "";
  return "/" + trimmed.replace(/^\/+|\/+$/g, "");
}

export function appPath(path: string): string {
  if (!path) return basePath || "/";
  if (/^(?:[a-z][a-z0-9+.-]*:|\/\/|#)/i.test(path)) return path;
  const normalized = path.startsWith("/") ? path : "/" + path;
  if (!basePath) return normalized;
  if (normalized === basePath || normalized.startsWith(basePath + "/")) return normalized;
  return basePath + normalized;
}

export function apiURL(path: string): string {
  return appPath(path);
}

export function absoluteAppURL(path: string): string {
  if (typeof window === "undefined") return appPath(path);
  return window.location.origin + appPath(path);
}

export function routePath(pathname?: string | null): string {
  const path = pathname || "/";
  if (!basePath) return path;
  if (path === basePath) return "/";
  if (path.startsWith(basePath + "/")) return path.slice(basePath.length) || "/";
  return path;
}
