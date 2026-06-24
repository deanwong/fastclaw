"use client";

import * as React from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import {
  SidebarGroup,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from "@/components/ui/sidebar";
import type { LucideIcon } from "lucide-react";
import { routePath } from "@/lib/base-path";
import { PlatformNavContext, isPlatformPath } from "@/components/sidebar";

export interface NavItem {
  title: string;
  // url is the navigation target. Optional when onClick is provided —
  // a click-only item (e.g. one that opens a dialog) has no destination.
  url?: string;
  icon: LucideIcon;
  // active overrides the default pathname-based prefix match. Use this
  // when two items share the same pathname and only differ in query
  // (e.g. "New chat" vs an open session under /agents/<id>/chat/, where
  // the prefix rule would highlight both).
  active?: boolean;
  // onClick replaces the default router.push when present. Used for
  // items that open a dialog instead of navigating.
  onClick?: () => void;
}

function isActive(pathname: string, href: string) {
  const norm = (s: string) => s.replace(/\/$/, "");
  return norm(pathname) === norm(href) || norm(pathname).startsWith(norm(href) + "/");
}

// label is optional — when omitted the SidebarGroupLabel row is skipped
// so the section blends in as an unlabeled cluster (used for the standalone
// Overview link and the footer Settings entry).
export function NavMain({
  label,
  items,
  size = "default",
}: {
  label?: string;
  items: NavItem[];
  size?: "default" | "sm" | "lg";
}) {
  const nextPathname = routePath(usePathname());
  const router = useRouter();
  const platformNav = React.useContext(PlatformNavContext);

  // When a PlatformNavContext is available, use its activePath for active-state
  // detection so the highlight updates instantly on keep-alive navigation
  // (window.history.pushState doesn't update usePathname).
  const currentPath = platformNav?.activePath ?? nextPathname;

  // Prefetch target routes on idle so soft nav is ready when the user
  // clicks — mirrors what <Link> does automatically, but we're opting out
  // of Link below to guarantee client-side nav. Click-only items (no
  // url) have nothing to prefetch.
  React.useEffect(() => {
    items.forEach((item) => {
      if (item.url) router.prefetch(item.url);
    });
  }, [items, router]);

  // The Base UI SidebarMenuButton `render` prop merges through
  // React.cloneElement, which intermittently dropped Next <Link>'s
  // internal click handler (every click became a full page reload →
  // visible sidebar flicker). A plain <button> + programmatic
  // router.push gives a guaranteed client-side transition.
  return (
    <SidebarGroup>
      {label && <SidebarGroupLabel>{label}</SidebarGroupLabel>}
      <SidebarMenu className={size === "lg" ? "gap-1" : undefined}>
        {items.map((item) => {
          const active =
            item.active ?? (item.url ? isActive(currentPath, item.url) : false);
          const handleClick = item.onClick
            ? item.onClick
            : item.url
              ? () => {
                  // Only use keep-alive navigation for routes managed by
                  // SidebarLayout's platform pages (overview, agents list,
                  // models, admin, etc.). Agent-specific routes like
                  // /agents/:id/chat/ must go through router.push so
                  // Next.js handles them properly.
                  if (platformNav && isPlatformPath(item.url!)) {
                    platformNav.navigate(item.url!);
                  } else {
                    router.push(item.url!);
                  }
                }
              : undefined;
          return (
            <SidebarMenuItem key={item.url ?? item.title}>
              <SidebarMenuButton
                size={size === "lg" ? "default" : size}
                isActive={active}
                tooltip={item.title}
                className={
                  size === "lg"
                    ? "h-10 gap-2.5 px-2.5 text-sm [&_svg]:size-[18px] group-data-[collapsible=icon]:!p-2 group-data-[collapsible=icon]:[&_svg]:!size-4"
                    : undefined
                }
                onClick={handleClick}
                onMouseEnter={() => {
                  if (item.url) router.prefetch(item.url);
                }}
              >
                <item.icon />
                <span>{item.title}</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
          );
        })}
      </SidebarMenu>
    </SidebarGroup>
  );
}

// Exported for pages that want a real anchor with Next client-nav
// without the sidebar button chrome.
export { Link as NavLink };
