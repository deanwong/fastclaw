"use client";

import * as React from "react";
import { useRouter, usePathname } from "next/navigation";
import {
  SidebarGroup,
  SidebarGroupAction,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuAction,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
  useSidebar,
} from "@/components/ui/sidebar";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import {
  ChevronRightIcon,
  FolderOpenIcon,
  FolderLockIcon,
  FoldersIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  Trash2Icon,
} from "lucide-react";
import {
  createProject,
  deleteProject,
  moveChatSessionToProject,
  updateProject,
  type ProjectEntry,
  type ProjectWorkspaceMode,
} from "@/lib/api";
import {
  CHAT_DRAG_MIME,
  hasChatPayload,
  type SessionItem,
} from "@/components/nav-projects";
import { ChannelIcon, channelLabel } from "@/components/channel-icon";
import { ChatRowActions } from "@/components/chat-row-actions";
import { useLocale } from "@/i18n";
import { routePath } from "@/lib/base-path";
import { chatSessionStore } from "@/lib/chat-session-store";

// NavProjectsList is the "Projects" section of the agent sidebar. Each
// project expands inline to show its child chats; clicking "+ New chat"
// inside a project mints a session pre-bound to that project so the
// very first turn writes to projects/<pid>/.
//
// `sessions` is the full per-agent session list — we filter to those
// whose projectId matches each project. The flat NavSessions component
// is responsible for filtering OUT project sessions on its side so
// they don't double-render in the "Chats" section below.

export interface ProjectChatItem extends SessionItem {
  projectId?: string;
}

// Extracted into its own component so hooks are called at component level
// (not inside a .map() in the parent), respecting React's rules of hooks.
function ProjectSessionList({
  sessions,
  agentId,
  isOnChatRoute,
  activeSessionKey,
  onOpenSession,
  onMoved,
  sourceIsShared,
}: {
  sessions: ProjectChatItem[];
  agentId: string;
  isOnChatRoute: boolean;
  activeSessionKey: string | null;
  onOpenSession: (id: string) => void;
  onMoved: () => void;
  // A chat in a shared-workspace project can't be dragged out — its
  // files are merged into the shared folder and can't be split back
  // out (the backend refuses the move too). Disable the drag source.
  sourceIsShared: boolean;
}) {
  const { t } = useLocale();
  // Read the streaming status snapshot once for this render. Subscribing
  // to `subscribeAny` means this component re-renders whenever any
  // session's `sending` flag changes. That's at most twice per turn
  // (start + finish) and only for sessions in the current project's
  // expanded list — a negligible cost.
  const statuses = React.useSyncExternalStore(
    chatSessionStore.subscribeAny,
    chatSessionStore.getStatusSnapshot,
  );
  const hasChannelIcon = (channel?: string) => !!channel && channel !== "web";
  return (
    <SidebarMenuSub className="mx-0 gap-0 border-l-0 px-0 py-1">
      {sessions.map((s) => {
        const active = isOnChatRoute && activeSessionKey === s.id;
        const isSending = statuses.get(s.id) === true;
        const showIcon = !!s.thumbnailUrl || hasChannelIcon(s.channel);
        return (
          <SidebarMenuSubItem
            key={s.id}
            draggable={!sourceIsShared}
            onDragStart={
              sourceIsShared
                ? undefined
                : (e) => {
                    e.dataTransfer.setData(CHAT_DRAG_MIME, s.id);
                    e.dataTransfer.effectAllowed = "move";
                  }
            }
            title={sourceIsShared ? t("nav.moveChatNoSharedSource") : undefined}
            className="before:absolute before:left-[1.1rem] before:top-0 before:h-full before:w-px before:bg-sidebar-border/70 after:absolute after:left-[1.1rem] after:top-1/2 after:h-px after:w-4 after:bg-sidebar-border/70"
          >
            <SidebarMenuSubButton
              isActive={active}
              onClick={(e) => {
                e.preventDefault();
                onOpenSession(s.id);
              }}
              title={`${channelLabel(s.channel)} · ${s.title || s.id}`}
              className="h-8 rounded-lg py-1.5 pl-8 pr-8 text-[13px]"
            >
              {showIcon && (
                <span className="relative z-10 flex h-5 w-5 shrink-0 items-center justify-center rounded-md bg-sidebar text-sidebar-foreground/80 ring-1 ring-sidebar-border/70 [&_svg]:size-3.5">
                  {s.thumbnailUrl ? (
                    // eslint-disable-next-line @next/next/no-img-element
                    <img
                      src={s.thumbnailUrl}
                      alt=""
                      className="h-full w-full rounded-md object-cover"
                    />
                  ) : (
                    <ChannelIcon channel={s.channel} />
                  )}
                </span>
              )}
              <div className="min-w-0 flex-1 truncate leading-tight py-0.5">{s.title || s.id}</div>
              {isSending && (
                <div className="flex shrink-0 items-center justify-center gap-[3px] ml-1.5 mr-1" aria-label="Running">
                  <span
                    className="typing-dot h-[5px] w-[5px] rounded-full bg-emerald-500/80"
                    style={{ animationDelay: "0ms" }}
                  />
                  <span
                    className="typing-dot h-[5px] w-[5px] rounded-full bg-emerald-500/80"
                    style={{ animationDelay: "200ms" }}
                  />
                  <span
                    className="typing-dot h-[5px] w-[5px] rounded-full bg-emerald-500/80"
                    style={{ animationDelay: "400ms" }}
                  />
                </div>
              )}
            </SidebarMenuSubButton>
            <ChatRowActions
              agentId={agentId}
              session={{ id: s.id, title: s.title }}
              onChanged={onMoved}
              variant="menu-sub-item"
            />
          </SidebarMenuSubItem>
        );
      })}
    </SidebarMenuSub>
  );
}

export function NavProjectsList({
  agentId,
  projects,
  sessions,
  onChanged,
}: {
  agentId: string | null;
  projects: ProjectEntry[];
  sessions: ProjectChatItem[];
  // Caller refetches projects + sessions when this fires (rename, delete,
  // create chat). Same pattern as the `fastclaw:sessions-changed` event
  // NavSessions broadcasts; we keep it as a callback prop because the
  // Project state lives one level up in AppSidebar.
  onChanged: () => void;
}) {
  const router = useRouter();
  const pathname = usePathname();
  const currentPath = routePath(pathname);
  const { t } = useLocale();
  const [createOpen, setCreateOpen] = React.useState(false);
  const [editTarget, setEditTarget] = React.useState<ProjectEntry | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<ProjectEntry | null>(
    null,
  );
  // Open project IDs: clicking a project toggles its expand state. We
  // keep this as a Set so multiple projects can be expanded at once.
  const [expanded, setExpanded] = React.useState<Set<string>>(new Set());

  // useMemo must run before the early-return below or hook order
  // changes between renders when the active agent comes / goes.
  const sessionsByProject = React.useMemo(() => {
    const m = new Map<string, ProjectChatItem[]>();
    for (const s of sessions) {
      if (!s.projectId) continue;
      const arr = m.get(s.projectId) ?? [];
      arr.push(s);
      m.set(s.projectId, arr);
    }
    return m;
  }, [sessions]);

  // Two distinct "active project" signals — they look similar but
  // gate different things and resolving them together hid a subtle
  // bug where clicking a project from one of its sessions toggled
  // instead of navigating:
  //
  //   urlProjectId  — only set when the URL path is *exactly* the
  //                   project's empty new-chat state
  //                   `/agents/<aid>/project/<pid>/` (no session).
  //                   Drives the click-to-toggle branch below: a
  //                   click is "toggle" only when the user is
  //                   already sitting on the project's landing URL.
  //                   Anywhere else (including inside a session that
  //                   belongs to this project) clicks navigate.
  //
  //   activeProjectId — broader: also matches when the URL is on a
  //                     session whose project_id is this project.
  //                     Used purely for visual / expansion cues —
  //                     the row gets the `isActive` highlight and
  //                     auto-expands so the user always sees their
  //                     project's chats while reading any of them.
  const projectPathMatch = currentPath.match(/\/agents\/[^/]+\/project\/([^/]+)\/?$/);
  const urlProjectId = projectPathMatch ? projectPathMatch[1] : null;
  const sessionPathMatch = currentPath.match(/\/agents\/[^/]+\/chat\/([^/]+)\/?$/);
  const urlSessionId = sessionPathMatch ? sessionPathMatch[1] : null;
  const activeProjectId = React.useMemo(() => {
    if (urlProjectId) return urlProjectId;
    if (urlSessionId) {
      const sess = sessions.find((s) => s.id === urlSessionId);
      if (sess?.projectId) return sess.projectId;
    }
    return null;
  }, [urlProjectId, urlSessionId, sessions]);

  // Expand/collapse is driven *solely* by the chevron (toggleExpand).
  // We intentionally do NOT auto-expand the active project: clicking a
  // project title navigates (opens a fresh chat in that project scope)
  // and must never expand or collapse the row — otherwise switching
  // between two project titles would silently pop their chat lists open.

  // Track the URL we last asked the router to navigate to but haven't
  // yet observed in `pathname`. Rapid double/triple clicks on the same
  // project header used to stack one `router.push` per click; under
  // static-export each push fires its own RSC fetch, and stacking
  // enough of them drained the browser's 6-conn-per-origin pool so
  // subsequent clicks (and the in-flight SSE) went `pending` forever.
  // Hooks must run before the early-return below to keep call order
  // stable across renders.
  const inFlightTargetRef = React.useRef<string | null>(null);
  React.useEffect(() => {
    inFlightTargetRef.current = null;
  }, [currentPath]);
  const navigateOnce = React.useCallback(
    (target: string) => {
      const here =
        currentPath === target || currentPath === target.replace(/\/$/, "");
      if (here) return;
      if (inFlightTargetRef.current === target) return;
      inFlightTargetRef.current = target;
      router.push(target);
    },
    [currentPath, router],
  );

  if (!agentId) return null;

  const chatBase = `/agents/${agentId}/chat/`;
  const projectBase = `/agents/${agentId}/project/`;
  // Path form: /chat/<sid>/. Read it from pathname so the highlight
  // stays in sync with the URL (the legacy `?session=` code path
  // depended on a non-reactive `window.location.search` read).
  const activeSessionKey = urlSessionId;

  const toggleExpand = (id: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });
  };

  // onProjectClick: clicking a project header always opens a fresh chat
  // in the project (navigates to /project/<pid>/). Expand/collapse is
  // driven solely by the chevron (onToggle) so a title click has a single,
  // predictable meaning and never needs a second click to "take".
  const onProjectClick = (projectId: string) => {
    navigateOnce(`${projectBase}${encodeURIComponent(projectId)}/`);
  };

  const startNewChat = (projectId: string) => {
    // Used by the "..." dropdown's "New chat in project" item — same
    // navigation as the header click but skips the "currently in
    // project = toggle" branch so it always opens a fresh chat.
    navigateOnce(`${projectBase}${encodeURIComponent(projectId)}/`);
  };

  return (
    <>
      <SidebarGroup className="group-data-[collapsible=icon]:hidden">
        <SidebarGroupLabel>{t("nav.projects")}</SidebarGroupLabel>
        <SidebarGroupAction
          aria-label={t("nav.newProject")}
          onClick={() => setCreateOpen(true)}
          render={
            <button>
              <PlusIcon className="size-4" />
            </button>
          }
        />
        <SidebarMenu>
          {projects.length === 0 && (
            <SidebarMenuItem>
              <div className="px-2 py-1.5 text-xs text-muted-foreground">
                {t("nav.projects")} — {t("agents.noAgents").toLowerCase()}
              </div>
            </SidebarMenuItem>
          )}
          {projects.map((p) => {
            const isOpen = expanded.has(p.id);
            const projectSessions = sessionsByProject.get(p.id) ?? [];
            return (
              <ProjectRow
                key={p.id}
                project={p}
                open={isOpen}
                isActive={activeProjectId === p.id}
                onClick={() => onProjectClick(p.id)}
                onToggle={() => toggleExpand(p.id)}
                onEdit={() => setEditTarget(p)}
                onDelete={() => setDeleteTarget(p)}
                onNewChat={() => startNewChat(p.id)}
                sessions={projectSessions}
                activeSessionKey={activeSessionKey}
                onOpenSession={(sid) =>
                  navigateOnce(`${chatBase}${encodeURIComponent(sid)}/`)
                }
                isOnChatRoute={currentPath.startsWith(chatBase)}
                allSessions={sessions}
                agentId={agentId}
                onMoved={() => {
                  // Auto-expand the destination project after a drop so
                  // the user immediately sees their chat land in its
                  // new home, then trigger a refetch.
                  setExpanded((prev) => {
                    if (prev.has(p.id)) return prev;
                    const next = new Set(prev);
                    next.add(p.id);
                    return next;
                  });
                  onChanged();
                }}
              />
            );
          })}
        </SidebarMenu>
      </SidebarGroup>

      <CreateProjectDialog
        open={createOpen}
        agentId={agentId}
        onOpenChange={(v) => setCreateOpen(v)}
        onCreated={onChanged}
      />
      <EditProjectDialog
        target={editTarget}
        agentId={agentId}
        onClose={() => setEditTarget(null)}
        onSaved={onChanged}
      />
      <DeleteProjectDialog
        target={deleteTarget}
        agentId={agentId}
        onClose={() => setDeleteTarget(null)}
        onDeleted={onChanged}
      />
    </>
  );
}

function ProjectRow({
  project,
  open,
  isActive,
  onClick,
  onToggle,
  onEdit,
  onDelete,
  onNewChat,
  sessions,
  activeSessionKey,
  onOpenSession,
  isOnChatRoute,
  allSessions,
  agentId,
  onMoved,
}: {
  project: ProjectEntry;
  open: boolean;
  // isActive marks the project the user is currently viewing — drives
  // the visual selection state on the header AND the click semantics
  // (active = toggle, inactive = navigate).
  isActive: boolean;
  onClick: () => void;
  // onToggle expands/collapses the row. Wired to the chevron only, so a
  // click on the title always navigates (opens a fresh chat) and the
  // chevron is the single control for show/hide of the chat list.
  onToggle: () => void;
  onEdit: () => void;
  onDelete: () => void;
  // onNewChat is wired up only via the "..." dropdown now — the
  // expanded sub-list no longer carries a "+ New chat" affordance
  // because clicking the project header itself opens a fresh chat in
  // the project (the `?project=<pid>` URL = empty new chat state).
  onNewChat: () => void;
  sessions: ProjectChatItem[];
  activeSessionKey: string | null;
  onOpenSession: (sessionId: string) => void;
  isOnChatRoute: boolean;
  // allSessions is the full per-agent list — needed during a drop to
  // look up the source chat's current projectId so a self-drop is a
  // cheap no-op instead of a wasted API roundtrip.
  allSessions: ProjectChatItem[];
  agentId: string;
  onMoved: () => void;
}) {
  const { isMobile } = useSidebar();
  const { t } = useLocale();
  const [dropActive, setDropActive] = React.useState(false);
  const isSharedTarget = project.workspaceMode === "shared";
  // Pending move awaiting user confirmation. HTML5 drop events are
  // synchronous and dataTransfer is dead once the handler returns, so we
  // snapshot the dragged chat here and defer the actual API call to the
  // confirm dialog's action.
  const [pendingMove, setPendingMove] = React.useState<{
    sessionId: string;
    chatTitle: string;
  } | null>(null);
  const onDragOver = (e: React.DragEvent) => {
    if (!hasChatPayload(e)) return;
    // Shared projects don't accept dragged chats — merging a chat's
    // files into the shared root strips its session identity and the
    // move can't be undone. Leave dropEffect at "none" so the cursor
    // shows the drag is rejected, and don't preventDefault (no drop).
    if (isSharedTarget) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    if (!dropActive) setDropActive(true);
  };
  const onDragLeave = () => setDropActive(false);
  const onDrop = (e: React.DragEvent) => {
    if (!hasChatPayload(e)) return;
    if (isSharedTarget) return;
    e.preventDefault();
    // Stop the parent "Chats" group from also handling this drop —
    // without this a drop on a project would also fire the loose-chat
    // detach handler.
    e.stopPropagation();
    setDropActive(false);
    const sid = e.dataTransfer.getData(CHAT_DRAG_MIME);
    if (!sid) return;
    const sess = allSessions.find((s) => s.id === sid);
    if (sess && sess.projectId === project.id) return;
    // Confirm before moving — the chat's workspace files move too.
    setPendingMove({ sessionId: sid, chatTitle: sess?.title || sid });
  };
  const confirmMove = async () => {
    if (!pendingMove) return;
    const { sessionId } = pendingMove;
    setPendingMove(null);
    const res = await moveChatSessionToProject(agentId, sessionId, project.id);
    if (res?.error) {
      console.error("move chat to project failed:", res.error);
      window.alert(t("nav.moveChatFailed", { error: res.error }));
      return;
    }
    onMoved();
  };
  return (
    <SidebarMenuItem
      onDragOver={onDragOver}
      onDragLeave={onDragLeave}
      onDrop={onDrop}
      className={dropActive ? "rounded-md outline outline-2 outline-primary/40" : ""}
    >
      <SidebarMenuButton
        tooltip={project.name}
        isActive={isActive}
        onClick={onClick}
        className="h-9 min-h-9 rounded-lg py-2 pl-2 pr-8 font-medium"
      >
        <span
          role="button"
          tabIndex={-1}
          aria-label={open ? t("nav.collapseProject") : t("nav.expandProject")}
          aria-expanded={open}
          onClick={(e) => {
            // Chevron is the sole expand/collapse control; stop the click
            // from bubbling to the button's navigate handler so the title
            // and the arrow do different things.
            e.stopPropagation();
            onToggle();
          }}
          className="-my-1 -ml-1 flex size-6 shrink-0 items-center justify-center rounded-md hover:bg-sidebar-accent"
        >
          <ChevronRightIcon
            className={
              "size-3.5 text-sidebar-foreground/55 transition-transform duration-200 ease-out " +
              (open ? "rotate-90" : "rotate-0")
            }
          />
        </span>
        <span
          className={
            // Mode color is constant (green = shared, blue = private) and
            // is NOT overridden by the active highlight — otherwise clicking
            // a shared project would flip its green logo to the primary blue
            // and blur the shared/private distinction.
            "flex h-5 w-5 shrink-0 items-center justify-center rounded-md ring-1 [&_svg]:size-3.5 " +
            (project.workspaceMode === "shared"
              ? "bg-emerald-500/10 text-emerald-600 ring-emerald-500/25 dark:text-emerald-400"
              : "bg-sky-500/10 text-sky-600 ring-sky-500/25 dark:text-sky-400")
          }
          title={
            project.workspaceMode === "shared"
              ? t("nav.projectModeSharedLabel")
              : t("nav.projectModeIsolatedLabel")
          }
        >
          {project.workspaceMode === "shared" ? (
            <FoldersIcon />
          ) : open ? (
            <FolderOpenIcon />
          ) : (
            <FolderLockIcon />
          )}
        </span>
        <span className="min-w-0 flex-1 truncate">{project.name}</span>
        <span className="ml-1 shrink-0 rounded-md bg-sidebar-accent/60 px-1.5 py-0.5 text-[10px] font-medium leading-none text-sidebar-foreground/60">
          {sessions.length}
        </span>
      </SidebarMenuButton>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <SidebarMenuAction showOnHover>
              <MoreHorizontalIcon />
              <span className="sr-only">Project actions</span>
            </SidebarMenuAction>
          }
        />
        <DropdownMenuContent
          className="w-44 rounded-lg"
          side={isMobile ? "bottom" : "right"}
          align={isMobile ? "end" : "start"}
        >
          <DropdownMenuItem onClick={onNewChat}>
            <PlusIcon className="text-muted-foreground" />
            <span>{t("nav.newChatInProject")}</span>
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem onClick={onEdit}>
            <PencilIcon className="text-muted-foreground" />
            <span>{t("common.edit")}</span>
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={onDelete}
            className="text-destructive focus:text-destructive"
          >
            <Trash2Icon className="text-destructive" />
            <span>{t("common.delete")}</span>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {sessions.length > 0 && (
        <div
          className={
            "grid overflow-hidden transition-[grid-template-rows,opacity] duration-200 ease-out " +
            (open ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0")
          }
          aria-hidden={!open}
        >
          <div className="min-h-0 overflow-hidden">
            <ProjectSessionList
              sessions={sessions}
              agentId={agentId}
              isOnChatRoute={isOnChatRoute}
              activeSessionKey={activeSessionKey}
              onOpenSession={onOpenSession}
              onMoved={onMoved}
              sourceIsShared={isSharedTarget}
            />
          </div>
        </div>
      )}
      <AlertDialog
        open={!!pendingMove}
        onOpenChange={(v) => !v && setPendingMove(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("nav.moveChatConfirmTitle")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("nav.moveChatConfirmToProject", {
                chat: pendingMove?.chatTitle ?? "",
                project: project.name,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("nav.moveChatCancel")}</AlertDialogCancel>
            <AlertDialogAction onClick={confirmMove}>
              {t("nav.moveChatConfirmAction")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </SidebarMenuItem>
  );
}

function CreateProjectDialog({
  open,
  agentId,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  agentId: string;
  onOpenChange: (v: boolean) => void;
  onCreated: () => void;
}) {
  const { t } = useLocale();
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [mode, setMode] = React.useState<ProjectWorkspaceMode>("isolated_sessions");
  const [saving, setSaving] = React.useState(false);

  React.useEffect(() => {
    if (open) {
      setName("");
      setDescription("");
      setMode("isolated_sessions");
    }
  }, [open]);

  const save = async () => {
    const n = name.trim();
    if (!n) return;
    setSaving(true);
    try {
      const res = await createProject(agentId, {
        name: n,
        description: description.trim() || undefined,
        workspaceMode: mode,
      });
      if ("error" in res && res.error) return;
      onCreated();
      onOpenChange(false);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("nav.newProjectTitle")}</DialogTitle>
          <DialogDescription>
            {t("nav.newProjectDescription")}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div>
            <label className="mb-1 block text-xs font-medium">{t("nav.projectNameLabel")}</label>
            <Input
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t("nav.projectNamePlaceholder")}
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium">
              {t("nav.projectDescriptionOptional")}
            </label>
            <Textarea
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder={t("nav.projectDescriptionPlaceholder")}
              rows={3}
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium">
              {t("nav.projectModeLabel")}
            </label>
            <div className="grid grid-cols-2 gap-2">
              {(
                [
                  {
                    value: "isolated_sessions" as const,
                    Icon: FolderLockIcon,
                    label: t("nav.projectModeIsolatedLabel"),
                    hint: t("nav.projectModeIsolatedHint"),
                  },
                  {
                    value: "shared" as const,
                    Icon: FoldersIcon,
                    label: t("nav.projectModeSharedLabel"),
                    hint: t("nav.projectModeSharedHint"),
                  },
                ]
              ).map(({ value, Icon, label, hint }) => {
                const selected = mode === value;
                return (
                  <button
                    key={value}
                    type="button"
                    onClick={() => setMode(value)}
                    aria-pressed={selected}
                    className={
                      "flex flex-col gap-1 rounded-lg border p-3 text-left transition-colors " +
                      (selected
                        ? "border-primary bg-primary/5 ring-1 ring-primary/20"
                        : "border-border hover:bg-muted/40")
                    }
                  >
                    <span className="flex items-center gap-1.5 text-xs font-medium">
                      <Icon
                        className={
                          "size-3.5 " + (selected ? "text-primary" : "text-muted-foreground")
                        }
                      />
                      {label}
                    </span>
                    <span className="text-[11px] leading-snug text-muted-foreground">
                      {hint}
                    </span>
                  </button>
                );
              })}
            </div>
          </div>
        </div>
        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={saving}
          >
            {t("common.cancel")}
          </Button>
          <Button onClick={save} disabled={saving || !name.trim()}>
            {saving ? t("common.creating") : t("common.create")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function EditProjectDialog({
  target,
  agentId,
  onClose,
  onSaved,
}: {
  target: ProjectEntry | null;
  agentId: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useLocale();
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [saving, setSaving] = React.useState(false);

  React.useEffect(() => {
    setName(target?.name ?? "");
    setDescription(target?.description ?? "");
  }, [target]);

  if (!target) return null;

  const save = async () => {
    const n = name.trim();
    if (!n) return;
    setSaving(true);
    try {
      const res = await updateProject(agentId, target.id, {
        name: n,
        description: description.trim(),
      });
      if ("error" in res && res.error) return;
      onSaved();
      onClose();
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={!!target} onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("nav.editProjectTitle")}</DialogTitle>
          <DialogDescription>
            {t("nav.editProjectDescription")}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div>
            <label className="mb-1 block text-xs font-medium">{t("nav.projectNameLabel")}</label>
            <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium">
              {t("common.description")}
            </label>
            <Textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={3} />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={saving}>
            {t("common.cancel")}
          </Button>
          <Button onClick={save} disabled={saving || !name.trim()}>
            {saving ? t("common.saving") : t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function DeleteProjectDialog({
  target,
  agentId,
  onClose,
  onDeleted,
}: {
  target: ProjectEntry | null;
  agentId: string;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const { t } = useLocale();
  const [error, setError] = React.useState<string>("");
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (target) setError("");
  }, [target]);

  const onConfirm = async () => {
    if (!target) return;
    setBusy(true);
    try {
      const res = await deleteProject(agentId, target.id);
      if (res.error) {
        // Server returned 409 with sessionCount when the project still
        // owns chats — surface a hint instead of just "delete failed".
        if (res.sessionCount && res.sessionCount > 0) {
          setError(
            t("nav.deleteProjectHasChats", { count: res.sessionCount }),
          );
        } else {
          setError(res.error);
        }
        return;
      }
      onDeleted();
      onClose();
    } finally {
      setBusy(false);
    }
  };

  return (
    <AlertDialog open={!!target} onOpenChange={(v) => !v && onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t("nav.deleteProject")}</AlertDialogTitle>
          <AlertDialogDescription>
            {t("nav.deleteProjectConfirm", { name: target?.name ?? "" })}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {error && (
          <div className="rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-xs text-destructive">
            {error}
          </div>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{t("common.cancel")}</AlertDialogCancel>
          <AlertDialogAction
            onClick={onConfirm}
            disabled={busy}
            className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
          >
            {busy ? t("common.creating") : t("common.delete")}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
