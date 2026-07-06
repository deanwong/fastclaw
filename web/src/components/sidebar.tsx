"use client";

import * as React from "react";
import dynamic from "next/dynamic";
import { usePathname, useSearchParams } from "next/navigation";
import { AppSidebar } from "@/components/app-sidebar";
import {
  SidebarInset,
  SidebarProvider,
  SidebarTrigger,
} from "@/components/ui/sidebar";
import { Skeleton } from "@/components/ui/skeleton";
import { appPath, routePath } from "@/lib/base-path";

// ─── Platform keep-alive routing ──────────────────────────────────────────────
//
// Platform pages (概览, 智能体 list, 模型, 会话, 用户, etc.) are imported here
// and managed with a lazy-mount + CSS-hidden pattern, exactly like the dialog
// tabs. The first visit to a route mounts the component and fires its data
// fetches; subsequent visits just toggle visibility. This eliminates the
// mount→skeleton→fetch→render cycle that caused the visible flash on every
// nav click.
//
// Pages are loaded with `next/dynamic` + `ssr:false` so their bundles are
// only pulled in when a user actually visits that section, keeping the initial
// bundle lean.

function PageSkeleton() {
  return (
    <div className="p-6 space-y-6 max-w-5xl mx-auto">
      <div>
        <Skeleton className="h-8 w-48" />
        <Skeleton className="h-4 w-64 mt-2" />
      </div>
      <div className="mt-6 flex flex-col gap-4">
        <Skeleton className="h-[250px] w-full" />
      </div>
    </div>
  );
}

const OverviewPage      = dynamic(() => import("@/app/overview/page"),     { ssr: false, loading: () => <PageSkeleton /> });
const AgentsListPage    = dynamic(() => import("@/app/agents/page"),       { ssr: false, loading: () => <PageSkeleton /> });
const ModelsPage        = dynamic(() => import("@/app/models/page"),       { ssr: false, loading: () => <PageSkeleton /> });
const SkillsPage        = dynamic(() => import("@/app/skills/page"),       { ssr: false, loading: () => <PageSkeleton /> });
const ToolsPage         = dynamic(() => import("@/app/tools/page"),        { ssr: false, loading: () => <PageSkeleton /> });
const WorkspaceUsagePage= dynamic(() => import("@/app/workspace-usage/page"),{ ssr: false, loading: () => <PageSkeleton /> });
const AdminUsersPage    = dynamic(() => import("@/app/admin/users/page"),  { ssr: false, loading: () => <PageSkeleton /> });
const AdminGroupsPage   = dynamic(() => import("@/app/admin/groups/page"), { ssr: false, loading: () => <PageSkeleton /> });
const AdminPlatformAssistantPage = dynamic(() => import("@/app/admin/platform-assistant/page"), { ssr: false, loading: () => <PageSkeleton /> });
const AdminChatsPage    = dynamic(() => import("@/app/admin/chats/page"),  { ssr: false, loading: () => <PageSkeleton /> });
const AdminUsagePage    = dynamic(() => import("@/app/admin/usage/page"),  { ssr: false, loading: () => <PageSkeleton /> });
const AdminWorkspaceUsagePage = dynamic(() => import("@/app/admin/workspace-usage/page"), { ssr: false, loading: () => <PageSkeleton /> });
const ApiKeysPage       = dynamic(() => import("@/app/apikeys/page"),      { ssr: false, loading: () => <PageSkeleton /> });

/** Maps canonical (trailing-slash) path → React component. */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const PLATFORM_PAGES: Record<string, React.ComponentType<any>> = {
  "/overview/":      OverviewPage,
  "/agents/":        AgentsListPage,
  "/models/":        ModelsPage,
  "/skills/":        SkillsPage,
  "/tools/":         ToolsPage,
  "/workspace-usage/": WorkspaceUsagePage,
  "/admin/groups/":  AdminGroupsPage,
  "/admin/platform-assistant/": AdminPlatformAssistantPage,
  "/admin/users/":   AdminUsersPage,
  "/admin/chats/":   AdminChatsPage,
  "/admin/usage/":   AdminUsagePage,
  "/admin/workspace-usage/": AdminWorkspaceUsagePage,
  "/apikeys/":       ApiKeysPage,
};

/** Returns the canonical platform path if `p` maps to one, else null. */
function toPlatformPath(p: string): string | null {
  const norm = p.endsWith("/") ? p : p + "/";
  return norm in PLATFORM_PAGES ? norm : null;
}

// Context exposed to NavMain so it can drive keep-alive navigation
// instead of calling router.push() for platform routes.
export interface PlatformNavContextValue {
  /** Currently visible platform route (canonical, trailing-slash). */
  activePath: string;
  /** Navigate to a platform route without a Next.js remount. */
  navigate: (path: string) => void;
}
export const PlatformNavContext = React.createContext<PlatformNavContextValue | null>(null);

/** Returns true when `p` maps to a keep-alive platform page managed by SidebarLayout. */
export function isPlatformPath(p: string): boolean {
  return toPlatformPath(p) !== null;
}

// ─── Page-header slot ─────────────────────────────────────────────────────────
// Pages call `usePageHeader(<jsx/>)` to render content to the right of the
// sidebar-trigger in the global sticky header. Chat uses this to show an
// editable session title next to the sidebar toggle.
interface PageHeaderContextValue {
  setNode: (node: React.ReactNode) => void;
}
const PageHeaderContext = React.createContext<PageHeaderContextValue | null>(null);

export function usePageHeader(node: React.ReactNode, deps: React.DependencyList = []) {
  const ctx = React.useContext(PageHeaderContext);
  React.useEffect(() => {
    if (!ctx) return;
    ctx.setNode(node);
    return () => ctx.setNode(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
}

export function SidebarLayout({ children }: { children: React.ReactNode }) {
  const [headerNode, setHeaderNode] = React.useState<React.ReactNode>(null);
  const searchParams = useSearchParams();
  // `?actAs=<uid>` means an admin / agent owner is viewing another
  // user's chat read-only. The platform sidebar belongs to the viewer's
  // session, not the impersonated user — hiding it (and its collapse
  // toggle) keeps the surface focused on the conversation being inspected.
  const isActAsView = !!searchParams?.get("actAs");

  // Current Next.js pathname — used to detect when a non-platform route
  // (e.g. an agent chat) takes over, and to sync on hard nav / back-forward.
  const nextPathname = routePath(usePathname());
  const initialPlatformPath = toPlatformPath(nextPathname);

  // activePlatformPath drives which platform panel is visible.
  // Initialised from the URL so direct navigations / refreshes land correctly.
  const [activePlatformPath, setActivePlatformPath] = React.useState<string>(
    () => initialPlatformPath ?? "/agents/",
  );

  // mountedPaths tracks which panels have been injected into the DOM.
  // Pages are mounted lazily on first visit — no background eager pre-mount,
  // which would render admin-only pages for non-admin users causing 403s and
  // TypeError crashes.
  const [mountedPaths, setMountedPaths] = React.useState<Set<string>>(
    () => new Set<string>(initialPlatformPath ? [initialPlatformPath] : []),
  );

  // Sync when the user uses browser back/forward or navigates to a platform
  // route via Next.js (e.g. from an external link).
  React.useEffect(() => {
    const p = toPlatformPath(nextPathname);
    if (!p) return;
    setActivePlatformPath(p);
    setMountedPaths((prev) =>
      prev.has(p) ? prev : new Set([...prev, p]),
    );
  // nextPathname is the only dep; activePlatformPath intentionally omitted
  // to avoid a feedback loop.
  }, [nextPathname]);

  /** Navigate to a platform route without triggering a Next.js page remount. */
  const navigatePlatform = React.useCallback((path: string) => {
    const norm = path.endsWith("/") ? path : path + "/";
    setActivePlatformPath(norm);
    setMountedPaths((prev) =>
      prev.has(norm) ? prev : new Set([...prev, norm]),
    );
    // Update the browser URL without a Next.js navigation so the address bar
    // stays in sync while the keep-alive components remain mounted.
    if (typeof window !== "undefined") {
      window.history.pushState(null, "", appPath(norm));
    }
  }, []);

  const platformNavValue = React.useMemo<PlatformNavContextValue>(
    () => ({ activePath: activePlatformPath, navigate: navigatePlatform }),
    [activePlatformPath, navigatePlatform],
  );

  const headerCtx = React.useMemo<PageHeaderContextValue>(
    () => ({ setNode: setHeaderNode }),
    [],
  );

  // Are we currently on a platform route from Next.js's perspective?
  const onPlatformRoute = toPlatformPath(nextPathname) !== null;

  // Platform panel area: all visited pages are kept in the DOM, inactive
  // ones are CSS-hidden so their state and data survive tab switches.
  const platformArea = (
    <PlatformNavContext.Provider value={platformNavValue}>
      {Array.from(mountedPaths).map((path) => {
        const Component = PLATFORM_PAGES[path];
        if (!Component) return null;
        // Hide all platform panels when viewing a non-platform route (like chat),
        // otherwise only show the active platform panel.
        const isVisible = onPlatformRoute && activePlatformPath === path;
        return (
          <div
            key={path}
            className={isVisible ? undefined : "hidden"}
          >
            <Component />
          </div>
        );
      })}
    </PlatformNavContext.Provider>
  );

  if (isActAsView) {
    return (
      <PageHeaderContext.Provider value={headerCtx}>
        <div className="flex min-h-svh flex-col">
          <header className="sticky top-0 z-20 flex h-12 items-center gap-2 bg-background border-b border-border px-3">
            {headerNode}
          </header>
          <div className="flex-1">{children}</div>
        </div>
      </PageHeaderContext.Provider>
    );
  }

  return (
    <PageHeaderContext.Provider value={headerCtx}>
      <SidebarProvider>
        <AppSidebar />
        <SidebarInset>
          <header className="sticky top-0 z-20 flex h-12 items-center gap-2 bg-background border-b border-border px-3">
            <SidebarTrigger className="-ml-1" />
            {headerNode}
          </header>
          <div className="flex-1">
            {/* Platform pages: kept alive with CSS-hidden toggling. */}
            {mountedPaths.size > 0 && platformArea}
            {/* Non-platform pages (agent routes, etc.): rendered by Next.js normally.
                Hidden when the user is on a platform route so we don't double-render. */}
            {!onPlatformRoute && children}
          </div>
        </SidebarInset>
      </SidebarProvider>
    </PageHeaderContext.Provider>
  );
}
