"use client";

import * as React from "react";
import {
  BrainIcon,
  ClockIcon,
  CoinsIcon,
  IdCardIcon,
  InfoIcon,
  LayersIcon,
  Palette,
  Plug,
  RadioIcon,
  ServerIcon,
  SparklesIcon,
  UserCog,
  Wand2Icon,
} from "lucide-react";

import { Dialog, DialogContent } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { useLocale } from "@/i18n";

import AgentProfilePanel from "@/components/agent-profile-panel";
import AgentCustomizePage from "@/app/agents/[id]/customize/page";
import AgentModelsPage from "@/app/agents/[id]/models/page";
import AgentContextPage from "@/app/agents/[id]/context/page";
import AgentSkillsPage from "@/app/agents/[id]/skills/page";
import AgentMCPPage from "@/app/agents/[id]/mcp/page";
import AgentPluginsPage from "@/app/agents/[id]/plugins/page";
import AgentChannelsPage from "@/app/agents/[id]/channels/page";
import AgentSchedulerPage from "@/app/agents/[id]/scheduler/page";
import AgentUsagePage from "@/app/agents/[id]/usage/page";
import AccountSettingsPage from "@/app/settings/account/page";
import GeneralSettingsPage from "@/app/settings/general/page";
import UserModelsPage from "@/app/models/page";
import { useSettingsAccess } from "@/components/settings-access";

export type AgentSettingsTab =
  | "profile"
  | "customize"
  | "models"
  | "context"
  | "skills"
  | "mcp"
  | "plugins"
  | "channels"
  | "scheduler"
  | "usage"
  | "account"
  | "general";

type TabIcon = React.ComponentType<{ className?: string }>;

const AGENT_TABS: Array<{ id: AgentSettingsTab; label: string; icon: TabIcon }> = [
  { id: "profile", label: "agentSettings.profile", icon: IdCardIcon },
  { id: "customize", label: "agentSettings.customize", icon: Wand2Icon },
  { id: "models", label: "agentSettings.models", icon: BrainIcon },
  { id: "context", label: "agentSettings.context", icon: LayersIcon },
  { id: "skills", label: "agentSettings.skills", icon: SparklesIcon },
  { id: "mcp", label: "agentSettings.mcp", icon: ServerIcon },
  { id: "plugins", label: "agentSettings.plugins", icon: Plug },
  { id: "channels", label: "agentSettings.channels", icon: RadioIcon },
  { id: "scheduler", label: "agentSettings.scheduler", icon: ClockIcon },
  { id: "usage", label: "agentSettings.usage", icon: CoinsIcon },
];

// Runtime intentionally lives only on the standalone /settings/runtime
// page (super_admin-gated) — it's a deployment-wide knob, not the kind
// of thing the average chatter wants in their per-agent dialog.
const USER_TABS: Array<{ id: AgentSettingsTab; label: string; icon: TabIcon }> = [
  { id: "account", label: "agentSettings.account", icon: UserCog },
  { id: "general", label: "agentSettings.general", icon: Palette },
];

export const CLOSE_AGENT_SETTINGS_EVENT = "fastclaw:close-agent-settings";

// Tabbed configuration panel. Hosts both the per-agent pages
// (Customize / Models / Skills / Channels / Scheduler) and the
// per-user pages (Account / General / Runtime[admin-only]) so a
// click on the sidebar Settings button covers everything the user
// could want to change. Each tab mounts the existing page component
// lazily — switching tabs unmounts the previous panel, which is fine
// because the pages are self-contained and re-fetch on mount.
//
// role="viewer" hides the owner-only Agent tabs (Profile, Customize,
// Skills, Scheduler, Usage) and only exposes Models + Channels under
// Agent — viewers can pin their own model for the shared agent and
// bind their own IM accounts, but can't touch the agent's identity /
// skills / scheduling. The Models tab id is shared with owners; the
// render branch below picks the agent-scope page for owners and the
// user-scope page for viewers (same tab slot, different writer).
export function AgentSettingsDialog({
  open,
  onOpenChange,
  defaultTab,
  role = "owner",
  userOnly = false,
  isAdmin = false,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  defaultTab?: AgentSettingsTab;
  role?: "owner" | "viewer";
  // userOnly hides the Agent section entirely. Used by the platform
  // sidebar's Settings button, which has no agent context — it should
  // only expose Account + General.
  userOnly?: boolean;
  // isAdmin gates super_admin-only tabs (currently just About — the
  // gateway version + upgrade hint is operator info, not end-user info).
  isAdmin?: boolean;
}) {
  const agentTabs = userOnly
    ? []
    : role === "viewer"
      ? AGENT_TABS.filter((t) => t.id === "models" || t.id === "channels")
      : AGENT_TABS;
  const { showAccountSettings } = useSettingsAccess();
  const userTabs = React.useMemo(() => {
    if (!showAccountSettings) {
      return USER_TABS.filter((t) => t.id !== "account");
    }
    return USER_TABS;
  }, [showAccountSettings]);
  // Pick the landing tab: userOnly opens on General (User section);
  // viewers land on Models (the first Agent tab they have); owners on
  // Profile.
  const initialTab: AgentSettingsTab =
    defaultTab ??
    (userOnly ? "general" : role === "viewer" ? "models" : "profile");
  const [tab, setTab] = React.useState<AgentSettingsTab>(initialTab);
  const { t } = useLocale();

  // Tracks which tabs have been mounted at least once during this dialog
  // session. The first visit causes a real mount (and its data fetches);
  // subsequent visits just toggle CSS visibility — the component stays
  // alive so its state and fetched data are preserved, eliminating both
  // the remount flash and the redundant API calls.
  const [visited, setVisited] = React.useState<Set<AgentSettingsTab>>(
    () => new Set<AgentSettingsTab>([initialTab]),
  );

  // Reset to the requested tab whenever the dialog re-opens, so a fresh
  // click on the sidebar Settings button always lands on the same place.
  // Also reset the visited set so stale data from a previous open doesn't
  // persist into a new dialog session.
  const [mountAll, setMountAll] = React.useState(false);
  React.useEffect(() => {
    if (open) {
      setTab(initialTab);
      // Eager pre-mount: mount the active tab immediately so the dialog opens
      // fast. Then, 300ms later, inject all other allowed tabs into the DOM
      // as `hidden`. They fetch their data in the background, eliminating the
      // "first click" loading skeleton flash completely.
      const timer = setTimeout(() => setMountAll(true), 300);
      return () => clearTimeout(timer);
    } else {
      setMountAll(false);
    }
  }, [open, initialTab]);

  React.useEffect(() => {
    if (!showAccountSettings && tab === "account") {
      setTab("general");
    }
  }, [showAccountSettings, tab]);

  React.useEffect(() => {
    const close = () => onOpenChange(false);
    window.addEventListener(CLOSE_AGENT_SETTINGS_EVENT, close);
    return () => window.removeEventListener(CLOSE_AGENT_SETTINGS_EVENT, close);
  }, [onOpenChange]);

  const allowedTabs = React.useMemo(() => new Set<AgentSettingsTab>([
    ...agentTabs.map((t) => t.id),
    ...userTabs.map((t) => t.id),
  ]), [agentTabs, userTabs]);

  const renderTab = (id: AgentSettingsTab, content: React.ReactNode, wrapperClass = "") => {
    if (!allowedTabs.has(id)) return null;
    // Only skip mounting if we haven't reached the background mount phase
    // AND this isn't the active tab.
    if (!mountAll && tab !== id) return null;
    return (
      <div key={id} className={tab !== id ? "hidden" : wrapperClass}>
        {content}
      </div>
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className={cn(
          "p-0 gap-0 overflow-hidden",
          "h-[85vh] w-[95vw] max-w-[1100px] sm:max-w-[1100px]",
          "grid grid-cols-[220px_1fr] grid-rows-1",
        )}
      >
        <aside className="flex flex-col gap-1 border-r bg-muted/40 p-3 overflow-y-auto">
          {agentTabs.length > 0 && (
            <>
              <SectionLabel>{t("agentSettings.agentSection")}</SectionLabel>
              {agentTabs.map((tabDef) => (
                <TabButton
                  key={tabDef.id}
                  tab={{ ...tabDef, label: t(tabDef.label) }}
                  active={tab === tabDef.id}
                  onSelect={setTab}
                />
              ))}
            </>
          )}
          <SectionLabel className={agentTabs.length > 0 ? "mt-3" : undefined}>
            {t("agentSettings.userSection")}
          </SectionLabel>
          {userTabs.map((tabDef) => (
            <TabButton
              key={tabDef.id}
              tab={{ ...tabDef, label: t(tabDef.label) }}
              active={tab === tabDef.id}
              onSelect={setTab}
            />
          ))}
        </aside>
        {/* Lazy-mount + CSS-hidden pattern:
            A tab's component is mounted the FIRST time the user selects it,
            then kept alive (hidden) on subsequent tab switches. This eliminates
            the unmount→remount cycle that caused the flash and redundant API
            calls. `visited` tracks which tabs have been mounted so we never
            render a panel before the user has visited it. */}
        <div className="overflow-y-auto">
          {renderTab("profile", <AgentProfilePanel />)}
          {renderTab("customize", <AgentCustomizePage />)}
          {renderTab("models", role === "viewer" ? <UserModelsPage /> : <AgentModelsPage />)}
          {renderTab("context", <AgentContextPage />)}
          {renderTab("skills", <AgentSkillsPage />)}
          {renderTab("mcp", <AgentMCPPage />)}
          {renderTab("plugins", <AgentPluginsPage />)}
          {renderTab("channels", <AgentChannelsPage />)}
          {renderTab("scheduler", <AgentSchedulerPage />)}
          {renderTab("usage", <AgentUsagePage />)}
          {renderTab("account", <AccountSettingsPage />, "p-6 max-w-4xl")}
          {renderTab("general", <GeneralSettingsPage />, "p-6 max-w-4xl")}
        </div>
      </DialogContent>
    </Dialog>
  );
}

function SectionLabel({
  children,
  className,
}: {
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "px-2 pt-1 pb-2 text-xs font-medium uppercase tracking-wide text-muted-foreground",
        className,
      )}
    >
      {children}
    </div>
  );
}

function TabButton({
  tab,
  active,
  onSelect,
}: {
  tab: { id: AgentSettingsTab; label: string; icon: TabIcon };
  active: boolean;
  onSelect: (id: AgentSettingsTab) => void;
}) {
  const Icon = tab.icon;
  return (
    <button
      type="button"
      onClick={() => onSelect(tab.id)}
      className={cn(
        "flex items-center gap-2 rounded-md px-2.5 py-2 text-sm text-left",
        active
          ? "bg-accent text-accent-foreground font-medium"
          : "text-foreground/80 hover:bg-accent/50",
      )}
    >
      <Icon className="size-4 shrink-0" />
      <span>{tab.label}</span>
    </button>
  );
}
