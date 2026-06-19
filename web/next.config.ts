import type { NextConfig } from "next";
import bundleAnalyzer from "@next/bundle-analyzer";

// Bundle analyzer: run with `pnpm build:analyze` to generate
// .next/analyze/client.html and .next/analyze/nodejs.html
const withBundleAnalyzer = bundleAnalyzer({
  enabled: process.env.ANALYZE === "true",
  // Do not auto-open browser — analysis is typically run in CI or redirected
  // to a file; opening a browser tab in those contexts is unhelpful.
  openAnalyzer: false,
});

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

export default withBundleAnalyzer(nextConfig);
