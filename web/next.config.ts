import type { NextConfig } from "next";

function normalizeBasePath(raw?: string): string {
  const trimmed = (raw || "").trim();
  if (!trimmed || trimmed === "/") return "";
  return "/" + trimmed.replace(/^\/+|\/+$/g, "");
}

const basePath = normalizeBasePath(process.env.FASTCLAW_BASE_PATH || process.env.NEXT_PUBLIC_FASTCLAW_BASE_PATH);

const nextConfig: NextConfig = {
  output: 'export',
  trailingSlash: true,
  basePath,
  env: {
    NEXT_PUBLIC_FASTCLAW_BASE_PATH: basePath,
  },
  images: {
    unoptimized: true,
  },
};

export default nextConfig;
