"use client";

import { useRouter } from "next/navigation";
import { useCallback, useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Textarea } from "@/components/ui/textarea";
import { GroupPicker } from "@/components/group-picker";
import { UserPicker } from "@/components/user-picker";
import { SharedAgentsSection } from "@/components/shared-agents-section";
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
import { Skeleton } from "@/components/ui/skeleton";
import { Bot, Plus, Trash2, ImagePlus, Pencil, Copy, Check, UsersRound } from "lucide-react";
import { GroupManagementDialog } from "@/components/group-management-dialog";
import {
  adminListAgents,
  apiFetch,
  getAgentACL,
  getAgents,
  getMe,
  getPublicSharedAgents,
  getRestrictedSharedAgents,
  searchGroupOptions,
  searchUsers,
  createAgent,
  updateAgent,
  updateAgentACL,
  deleteAgent,
  listProviders,
  type AgentACLItem,
  type AgentDetail,
  type GroupOption,
  type SharedAgentsPage,
  type UserSummary,
  type ProviderRow,
} from "@/lib/api";
import { absoluteAppURL, apiURL, appPath } from "@/lib/base-path";
import { buildProviderModelOptions } from "@/lib/provider-presets";
import { copyText } from "@/lib/utils";
import { useLocale } from "@/i18n";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

interface OtherAgent {
  id: string;
  name: string;
  description?: string;
  userId: string;
  ownerUsername?: string;
  ownerEmail?: string;
  ownerDisplayName?: string;
}

type AgentVisibility = "private" | "restricted" | "public";
type CreateModelOption = { id: string; name: string };

function AgentAvatar({
  agent,
  bust,
  size = 48,
}: {
  agent: AgentDetail;
  bust?: number;
  size?: number;
}) {
  const [failed, setFailed] = useState(false);
  if (!agent.avatarUrl || failed) {
    return (
      <div
        className="flex shrink-0 items-center justify-center rounded-full bg-primary/10 dark:bg-primary/15 border border-primary/15"
        style={{ width: size, height: size }}
      >
        <Bot className="text-primary" style={{ width: size * 0.5, height: size * 0.5 }} />
      </div>
    );
  }
  const url = bust ? `${apiURL(agent.avatarUrl)}?v=${bust}` : apiURL(agent.avatarUrl);
  return (
    // eslint-disable-next-line @next/next/no-img-element
    <img
      src={url}
      alt={agent.name || agent.id}
      className="shrink-0 rounded-full object-cover"
      style={{ width: size, height: size }}
      onError={() => setFailed(true)}
    />
  );
}

export default function AgentsPage() {
  const router = useRouter();
  const [agents, setAgents] = useState<AgentDetail[]>([]);
  const { t } = useLocale();
  const [otherAgents, setOtherAgents] = useState<OtherAgent[]>([]);
  const [isAdmin, setIsAdmin] = useState(false);
  const isAdminRef = useRef(false);
  const [loading, setLoading] = useState(true);
  const [groupDialogOpen, setGroupDialogOpen] = useState(false);
  const [activeTab, setActiveTab] = useState<"own" | "shared" | "others">("own");
  // quotaLocked = true when the caller has agent_quota=0 (admin
  // provisions only). They can still browse /agents to see what's
  // been provisioned for them and jump into chat — we just hide the
  // Create button. If nothing has been provisioned yet, the empty
  // state tells them to contact their admin.
  const [quotaLocked, setQuotaLocked] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [editTarget, setEditTarget] = useState<AgentDetail | null>(null);
  const [deleteId, setDeleteId] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  // Bumped after avatar upload so <img> re-fetches the new file.
  const [avatarBust, setAvatarBust] = useState<Record<string, number>>({});

  // Create dialog state
  const [newName, setNewName] = useState("");
  const [newDescription, setNewDescription] = useState("");
  const [newAvatar, setNewAvatar] = useState<File | null>(null);
  const [newAvatarPreview, setNewAvatarPreview] = useState<string | null>(null);
  const [createError, setCreateError] = useState<string | null>(null);
  const [availableModels, setAvailableModels] = useState<CreateModelOption[]>([]);
  const [selectedModel, setSelectedModel] = useState<string>("");
  const createAvatarInput = useRef<HTMLInputElement>(null);

  // Edit dialog state
  const [editName, setEditName] = useState("");
  const [editDescription, setEditDescription] = useState("");
  const [editVisibility, setEditVisibility] = useState<AgentVisibility>("private");
  const [editAvatar, setEditAvatar] = useState<File | null>(null);
  const [editAvatarPreview, setEditAvatarPreview] = useState<string | null>(null);
  const [editError, setEditError] = useState<string | null>(null);
  const [editLinkCopied, setEditLinkCopied] = useState(false);
  const editAvatarInput = useRef<HTMLInputElement>(null);
  const [groupSearchResults, setGroupSearchResults] = useState<GroupOption[]>([]);
  const [selectedGroupsById, setSelectedGroupsById] = useState<Record<string, GroupOption>>({});
  const [editACLGroups, setEditACLGroups] = useState<string[]>([]);
  const [editACLUsers, setEditACLUsers] = useState<string[]>([]);
  const [knownUsersById, setKnownUsersById] = useState<Record<string, UserSummary>>({});
  const [groupSearchTerm, setGroupSearchTerm] = useState("");
  const [userSearchTerm, setUserSearchTerm] = useState("");
  const [userSearchResults, setUserSearchResults] = useState<UserSummary[]>([]);
  const [currentUser, setCurrentUser] = useState<{id: string, role: string} | null>(null);

  const resetCreateForm = () => {
    setNewName("");
    setNewDescription("");
    setNewAvatar(null);
    if (newAvatarPreview) URL.revokeObjectURL(newAvatarPreview);
    setNewAvatarPreview(null);
    setCreateError(null);
  };

  const resetEditForm = () => {
    setEditName("");
    setEditDescription("");
    setEditVisibility("private");
    setEditAvatar(null);
    if (editAvatarPreview) URL.revokeObjectURL(editAvatarPreview);
    setEditAvatarPreview(null);
    setEditError(null);
    setEditLinkCopied(false);
    setEditACLGroups([]);
    setEditACLUsers([]);
    setGroupSearchTerm("");
    setUserSearchTerm("");
    setUserSearchResults([]);
    setGroupSearchResults([]);
  };

  const openEdit = async (agent: AgentDetail) => {
    resetEditForm();
    setEditTarget(agent);
    setEditName(agent.name || "");
    setEditDescription(agent.description || "");
    setEditVisibility((agent.visibility || (agent.isPublic ? "public" : "private")) as AgentVisibility);
    const [acl] = await Promise.all([
      getAgentACL(agent.id).catch(() => ({ acl: [] as AgentACLItem[], visibility: agent.visibility })),
    ]);
    if (acl.visibility) setEditVisibility(acl.visibility);
    const aclGroupIds = acl.acl
      .filter((item) => item.principalType === "group")
      .map((item) => item.principalId);
    const aclUserIds = acl.acl
      .filter((item) => item.principalType === "user")
      .map((item) => item.principalId);
    setEditACLGroups(aclGroupIds);
    setEditACLUsers(aclUserIds);
    if (aclGroupIds.length > 0) {
      const matched = await Promise.all(
        aclGroupIds.map(async (groupId) => {
          const rows = await searchGroupOptions({ scope: "all", q: groupId, limit: 20 }).catch(() => [] as GroupOption[]);
          return rows.find((group) => group.id === groupId) || null;
        }),
      );
      setSelectedGroupsById((prev) => ({
        ...prev,
        ...Object.fromEntries(matched.filter((group): group is GroupOption => !!group).map((group) => [group.id, group])),
      }));
    }
    if (aclUserIds.length > 0) {
      const matched = await Promise.all(
        aclUserIds.map(async (userId) => {
          const rows = await searchUsers(userId).catch(() => [] as UserSummary[]);
          return rows.find((user) => user.id === userId) || null;
        }),
      );
      setKnownUsersById((prev) => ({
        ...prev,
        ...Object.fromEntries(matched.filter((user): user is UserSummary => !!user).map((user) => [user.id, user])),
      }));
    }
  };

  const fetchAgents = useCallback(async (adminOverride?: boolean) => {
    setLoading(true);
    // /api/agents returns the caller's owned agents only. Public agents
    // owned by other users surface as separate links — they don't auto-
    // populate the dashboard list.
    const list = await getAgents().catch(() => [] as AgentDetail[]);
    setAgents(list);
    // Admins also see other users' agents (read-only) below their own.
    // We resolve isAdmin from /api/me and only call adminListAgents
    // when entitled — non-admins would 403 and the UI would flash an error.
    const admin = adminOverride ?? isAdminRef.current;
    if (admin) {
      const visibleIds = new Set(list.map((a) => a.id));
      const res = await adminListAgents().catch(() => null);
      const all: OtherAgent[] = (res?.agents || []) as OtherAgent[];
      setOtherAgents(all.filter((a) => !visibleIds.has(a.id)));
    } else {
      setOtherAgents([]);
    }
    setLoading(false);
  }, []);

  const ownedAgents = agents;
  const loadPublicSharedAgents = (offset: number, limit: number): Promise<SharedAgentsPage> =>
    getPublicSharedAgents(offset, limit);
  const loadRestrictedSharedAgents = (offset: number, limit: number): Promise<SharedAgentsPage> =>
    getRestrictedSharedAgents(offset, limit);

  useEffect(() => {
    let aborted = false;
    getMe()
      .then((me) => {
        if (aborted) return;
        const user = me?.user;
        const admin = user?.role === "super_admin";
        if (user) setCurrentUser({ id: user.id, role: user.role });
        isAdminRef.current = admin;
        setIsAdmin(admin);
        setQuotaLocked(user?.agentQuota === 0);
        fetchAgents(admin);
      })
      .catch(() => {
        if (!aborted) fetchAgents(false);
      });
    return () => {
      aborted = true;
    };
  }, [fetchAgents]);

  useEffect(() => {
    if (!groupSearchTerm.trim()) {
      setGroupSearchResults([]);
      return;
    }
    let aborted = false;
    searchGroupOptions({ scope: "all", q: groupSearchTerm, limit: 20 })
      .then((rows) => {
        if (aborted) return;
        setGroupSearchResults(rows);
        setSelectedGroupsById((prev) => ({
          ...prev,
          ...Object.fromEntries(rows.map((group) => [group.id, group])),
        }));
      })
      .catch(() => {
        if (!aborted) setGroupSearchResults([]);
      });
    return () => {
      aborted = true;
    };
  }, [groupSearchTerm]);

  useEffect(() => {
    if (!userSearchTerm.trim()) {
      setUserSearchResults([]);
      return;
    }
    let aborted = false;
    searchUsers(userSearchTerm)
      .then((rows) => {
        if (aborted) return;
        setUserSearchResults(rows);
        setKnownUsersById((prev) => ({
          ...prev,
          ...Object.fromEntries(rows.map((user) => [user.id, user])),
        }));
      })
      .catch(() => {
        if (!aborted) setUserSearchResults([]);
      });
    return () => {
      aborted = true;
    };
  }, [userSearchTerm]);

  // agent_quota === 0 means the caller can't self-create — we hide the Create button but still
  // render the list so they can see admin-provisioned agents and
  // jump into chat.
  async function uploadAvatar(agentID: string, file: File) {
    const fd = new FormData();
    fd.append("file", file, "avatar.png");
    await apiFetch(`/api/agents/${agentID}/files`, { method: "POST", body: fd });
    setAvatarBust((m) => ({ ...m, [agentID]: Date.now() }));
  }

  const handleOpenCreate = async () => {
    // Before opening the dialog, check if there are any available models.
    const asAdmin = currentUser?.role === "super_admin";
    const [sysRes, userRes] = await Promise.all([
      listProviders("system", "").catch(() => null),
      asAdmin ? Promise.resolve(null) : listProviders("user", currentUser?.id || "").catch(() => null),
    ]);
    const sysRows = Array.isArray(sysRes?.providers) ? sysRes.providers : [];
    const userRows = Array.isArray(userRes?.providers) ? userRes.providers : [];
    const providers = [...sysRows, ...userRows] as ProviderRow[];
    
    const modelOpts: CreateModelOption[] = buildProviderModelOptions(providers).map((opt) => ({
      id: opt.value,
      name: opt.label,
    }));

    if (modelOpts.length === 0) {
      setCreateError("NO_MODELS");
      setAvailableModels([]);
      setSelectedModel("");
    } else {
      setCreateError(null);
      setAvailableModels(modelOpts);
      setSelectedModel(modelOpts[0].id);
    }
    setCreateOpen(true);
  };

  const handleCreate = async () => {
    if (!newName.trim() || createError === "NO_MODELS") return;
    setSaving(true);
    setCreateError(null);
    const resp = await createAgent({
      name: newName.trim(),
      description: newDescription.trim() || undefined,
      model: selectedModel || undefined,
    });
    if (resp && (resp.ok === false || resp.error)) {
      setCreateError(resp.error || "Failed to create agent");
      setSaving(false);
      return;
    }
    const newId: string | undefined = resp?.agent?.id;
    if (newId && newAvatar) {
      try {
        await uploadAvatar(newId, newAvatar);
      } catch {
        // non-fatal — agent is created; avatar can be retried via Edit
      }
    }
    setSaving(false);
    setCreateOpen(false);
    resetCreateForm();
    fetchAgents();
  };
  const selectedModelLabel =
    availableModels.find((m) => m.id === selectedModel)?.name || selectedModel;

  const handleEdit = async () => {
    if (!editTarget || !editName.trim()) return;
    setSaving(true);
    setEditError(null);
    const resp = await updateAgent(editTarget.id, {
      name: editName.trim(),
      description: editDescription.trim(),
      visibility: editVisibility,
      isPublic: editVisibility === "public",
    });
    if (resp && (resp.ok === false || resp.error)) {
      setEditError(resp.error || "Failed to update agent");
      setSaving(false);
      return;
    }
    const aclResp = await updateAgentACL(editTarget.id, {
      visibility: editVisibility,
      entries:
        editVisibility === "restricted"
          ? [
              ...editACLGroups.map((id) => ({
                principalType: "group" as const,
                principalId: id,
                permission: "chat" as const,
              })),
              ...editACLUsers.map((id) => ({
                principalType: "user" as const,
                principalId: id,
                permission: "chat" as const,
              })),
            ]
          : [],
    });
    if (aclResp && aclResp.error) {
      setEditError(aclResp.error || "Failed to update access");
      setSaving(false);
      return;
    }
    if (editAvatar) {
      try {
        await uploadAvatar(editTarget.id, editAvatar);
      } catch {
        // non-fatal — text fields saved; user can retry avatar upload
      }
    }
    setSaving(false);
    setEditTarget(null);
    resetEditForm();
    fetchAgents();
  };

  const renderVisibilityBadge = (agent: AgentDetail) => {
    const visibility = (agent.visibility || (agent.isPublic ? "public" : "private")) as AgentVisibility;
    if (visibility === "public") {
      return (
        <Badge
          variant="outline"
          className="bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 border-emerald-500/20"
        >
          <span className="mr-1.5 inline-block h-1.5 w-1.5 rounded-full bg-emerald-500" />
          {t("agents.visibilityPublic")}
        </Badge>
      );
    }
    if (visibility === "restricted") {
      return (
        <Badge
          variant="outline"
          className="bg-blue-500/10 text-blue-700 dark:text-blue-300 border-blue-500/20"
        >
          {t("agents.visibilityRestricted")}
        </Badge>
      );
    }
    return (
      <Badge
        variant="outline"
        className="bg-muted/60 text-muted-foreground"
      >
        {t("agents.visibilityPrivate")}
      </Badge>
    );
  };

  const handleDelete = async () => {
    if (!deleteId) return;
    await deleteAgent(deleteId);
    setDeleteId(null);
    fetchAgents();
  };

  return (
    <div className="p-6 space-y-6 max-w-5xl mx-auto">
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-2xl font-semibold tracking-tight">{t("agents.title")}</h2>
          <p className="text-sm text-muted-foreground mt-1">
            {t("agents.subtitleAdmin")}
          </p>
        </div>
        {!quotaLocked && (
          <Button onClick={handleOpenCreate}>
            <Plus className="h-4 w-4 mr-2" />
            {t("agents.newAgent")}
          </Button>
        )}
      </div>

      {loading ? (
        <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {[1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-48" />
          ))}
        </div>
      ) : (
        <>
        <div className="flex gap-1 border-b border-border overflow-x-auto">
          <button
            onClick={() => setActiveTab("own")}
            className={`px-3 py-2 text-sm font-medium whitespace-nowrap border-b-2 transition-colors ${
              activeTab === "own"
                ? "border-primary text-primary"
                : "border-transparent text-muted-foreground hover:text-foreground"
            }`}
          >
            {t("agents.yourAgents")}
            <span className="ml-1.5 text-xs text-muted-foreground/70">
              {ownedAgents.length}
            </span>
          </button>
          <button
            onClick={() => setActiveTab("shared")}
            className={`px-3 py-2 text-sm font-medium whitespace-nowrap border-b-2 transition-colors ${
              activeTab === "shared"
                ? "border-primary text-primary"
                : "border-transparent text-muted-foreground hover:text-foreground"
            }`}
          >
            {t("agents.sharedWithMe")}
          </button>
          {isAdmin && otherAgents.length > 0 && (
            <button
              onClick={() => setActiveTab("others")}
              className={`px-3 py-2 text-sm font-medium whitespace-nowrap border-b-2 transition-colors ${
                activeTab === "others"
                  ? "border-primary text-primary"
                  : "border-transparent text-muted-foreground hover:text-foreground"
              }`}
            >
              {t("agents.othersAgents")}
              <span className="ml-1.5 text-xs text-muted-foreground/70">
                {otherAgents.length}
              </span>
            </button>
          )}
        </div>
        {activeTab === "own" && ownedAgents.length === 0 && (
          <div className="rounded-lg border border-border bg-card">
            <div className="flex flex-col items-center justify-center py-16 text-center">
              <div className="flex h-14 w-14 items-center justify-center rounded-2xl bg-primary/10 mb-4">
                <Bot className="h-7 w-7 text-primary" />
              </div>
              <p className="text-sm text-muted-foreground">
                {quotaLocked ? t("agents.noAgentsQuotaLocked") : t("agents.noAgents")}
              </p>
              {!quotaLocked && (
                <Button
                  onClick={handleOpenCreate}
                  variant="outline"
                  className="mt-4"
                >
                  {t("agents.createFirst")}
                </Button>
              )}
            </div>
          </div>
        )}
        {activeTab === "own" && ownedAgents.length > 0 && (
        <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {ownedAgents.map((agent) => (
            <div
              key={agent.id}
              className="group flex h-full flex-col rounded-lg border border-border bg-card p-5 transition-colors hover:bg-muted/50 cursor-pointer"
              onClick={() => (window.location.href = appPath(`/agents/${agent.id}/chat/`))}
            >
              <div className="flex items-start justify-between mb-4">
                <AgentAvatar agent={agent} bust={avatarBust[agent.id]} size={48} />
                {renderVisibilityBadge(agent)}
              </div>
              <p className="text-base font-medium mb-1 truncate">{agent.name || agent.id}</p>
              <p
                className={`font-mono text-xs text-muted-foreground truncate ${
                  agent.description ? "" : "mb-3"
                }`}
              >
                {agent.id}
              </p>
              {agent.description && (
                <p className="mt-2 mb-3 text-sm text-muted-foreground line-clamp-2">
                  {agent.description}
                </p>
              )}
              {/* mt-auto pins the action row to the card bottom so cards
                  with no description don't shrink — keeps the grid row
                  aligned regardless of content length. */}
              {/* quotaLocked users (agent_quota=0) are admin-provisioned —
                  they can browse and chat but can't mutate the agent
                  record, so hide Edit/Remove entirely. */}
              {!quotaLocked && (
                <div className="flex items-center gap-1 mt-auto pt-3 border-t border-border">
                  <Button
                    variant="ghost"
                    size="sm"
                    className="flex-1 h-8 text-xs"
                    onClick={(e) => {
                      e.stopPropagation();
                      openEdit(agent);
                    }}
                  >
                    <Pencil className="h-3 w-3 mr-1.5" />
                    {t("common.edit")}
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    className="flex-1 h-8 text-xs"
                    onClick={(e) => {
                      e.stopPropagation();
                      setGroupDialogOpen(true);
                    }}
                  >
                    <UsersRound className="h-3 w-3 mr-1.5" />
                    {t("groups.title") || "权限组"}
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    className="flex-1 h-8 text-xs text-destructive hover:text-destructive"
                    onClick={(e) => {
                      e.stopPropagation();
                      setDeleteId(agent.id);
                    }}
                  >
                    <Trash2 className="h-3 w-3 mr-1.5" />
                    {t("agents.remove")}
                  </Button>
                </div>
              )}
            </div>
          ))}
        </div>
        )}

        {activeTab === "shared" && (
          <div className="space-y-8">
            <SharedAgentsSection
              title={t("agents.publicSharedTitle")}
              description={t("agents.publicSharedDescription")}
              emptyText={t("agents.publicSharedEmpty")}
              badge={t("agents.visibilityPublic")}
              load={loadPublicSharedAgents}
            />
            <SharedAgentsSection
              title={t("agents.restrictedSharedTitle")}
              description={t("agents.restrictedSharedDescription")}
              emptyText={t("agents.restrictedSharedEmpty")}
              badge={t("agents.visibilityRestricted")}
              load={loadRestrictedSharedAgents}
            />
          </div>
        )}

        {isAdmin && otherAgents.length > 0 && activeTab === "others" && (
            <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
              {otherAgents.map((agent) => (
                <div
                  key={agent.id}
                  className="group flex h-full flex-col rounded-lg border border-border bg-card p-5 opacity-90 transition-colors hover:bg-muted/50 hover:opacity-100 cursor-pointer"
                  onClick={() =>
                    (window.location.href = appPath(`/agents/${agent.id}/chat/`))
                  }
                >
                  <div className="flex items-start justify-between mb-4">
                    <div className="flex shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-zinc-500 to-zinc-700 size-12">
                      <Bot className="text-white size-6" />
                    </div>
                    <Badge
                      variant="outline"
                      className="max-w-[60%] bg-muted/40 text-muted-foreground"
                    >
                      <span className="truncate">
                        {t("agents.ownerLabel")}: {agent.ownerDisplayName || agent.ownerUsername || agent.userId}
                      </span>
                    </Badge>
                  </div>
                  <p className="text-base font-medium mb-1 truncate">
                    {agent.name || agent.id}
                  </p>
                  <p
                    className={`font-mono text-xs text-muted-foreground truncate ${
                      agent.description ? "" : "mb-3"
                    }`}
                  >
                    {agent.id}
                  </p>
                  {agent.description && (
                    <p className="mt-2 mb-3 text-sm text-muted-foreground line-clamp-2">
                      {agent.description}
                    </p>
                  )}
                  <div className="mt-auto pt-3 border-t border-border">
                    <p className="text-xs text-muted-foreground">
                      {t("agents.readOnlyHint")}
                    </p>
                  </div>
                </div>
              ))}
            </div>
        )}
        </>
      )}

      {/* Create Dialog */}
      <Dialog
        open={createOpen}
        onOpenChange={(v) => {
          setCreateOpen(v);
          if (!v) resetCreateForm();
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("agents.createTitle")}</DialogTitle>
            <DialogDescription>
              The system generates a globally unique id (e.g.{" "}
              <code className="rounded bg-muted px-1 py-0.5 font-mono text-xs">agt_a1b2c3…</code>);
              everything below is for display.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4 py-2">
            <div className="flex items-start gap-4">
              <button
                type="button"
                onClick={() => createAvatarInput.current?.click()}
                className="group relative flex size-20 shrink-0 items-center justify-center overflow-hidden rounded-full border border-dashed bg-muted/40 transition hover:bg-muted"
                aria-label="Upload avatar"
              >
                {newAvatarPreview ? (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img src={newAvatarPreview} alt="avatar" className="size-full object-cover" />
                ) : (
                  <ImagePlus className="size-6 text-muted-foreground" />
                )}
                <input
                  ref={createAvatarInput}
                  type="file"
                  accept="image/*"
                  className="hidden"
                  onChange={(e) => {
                    const f = e.target.files?.[0] ?? null;
                    setNewAvatar(f);
                    if (newAvatarPreview) URL.revokeObjectURL(newAvatarPreview);
                    setNewAvatarPreview(f ? URL.createObjectURL(f) : null);
                  }}
                />
              </button>
              <div className="flex-1 space-y-2">
                <Label htmlFor="agent-name">{t("agents.nameLabel")}</Label>
                <Input
                  id="agent-name"
                  value={newName}
                  onChange={(e) => {
                    setNewName(e.target.value);
                    if (createError !== "NO_MODELS") {
                      setCreateError(null);
                    }
                  }}
                  placeholder={t("agents.namePlaceholder")}
                  autoFocus
                />
              </div>
            </div>
            <div className="space-y-2">
              <Label htmlFor="agent-desc">{t("agents.descriptionOptional")}</Label>
              <Textarea
                id="agent-desc"
                value={newDescription}
                onChange={(e) => setNewDescription(e.target.value)}
                placeholder={t("agents.descriptionPlaceholder")}
                rows={3}
              />
            </div>
            {availableModels.length > 0 && (
              <div className="space-y-2">
                <Label>{t("agents.defaultModel")}</Label>
                <div className="flex flex-col gap-2 rounded-md border border-primary/20 bg-primary/5 p-3 text-sm text-foreground/80 dark:text-foreground/80">
                  <p>{t("agents.defaultModelHint")}</p>
                  <Select value={selectedModel} onValueChange={(v: string | null) => { if (v) setSelectedModel(v) }}>
                    <SelectTrigger className="w-full">
                      <SelectValue placeholder={t("agents.selectModelPlaceholder")}>
                        {selectedModelLabel}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      {availableModels.map((m) => (
                        <SelectItem key={m.id} value={m.id}>
                          {m.name}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>
            )}
            {createError === "NO_MODELS" && (
              <div className="flex flex-col gap-3 rounded-md border border-amber-500/20 bg-amber-500/10 p-3 text-sm text-amber-600 dark:text-amber-500">
                <p>{t("agents.noModelsError")}</p>
                <Button
                  variant="outline"
                  className="w-fit"
                  onClick={() => {
                    setCreateOpen(false);
                    router.push("/models");
                  }}
                >
                  {t("agents.configureModels")}
                </Button>
              </div>
            )}
            {createError && createError !== "NO_MODELS" && (
              <p className="text-sm text-destructive">{createError}</p>
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button onClick={handleCreate} disabled={!newName.trim() || saving || createError === "NO_MODELS"}>
              {saving ? t("common.creating") : t("agents.createTitle")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Edit Dialog */}
      <Dialog
        open={editTarget !== null}
        onOpenChange={(v) => {
          if (!v) {
            setEditTarget(null);
            resetEditForm();
          }
        }}
      >
        <DialogContent className="max-h-[85vh] sm:max-w-[850px] grid-rows-[auto_minmax(0,1fr)_auto]">
          <DialogHeader>
            <DialogTitle>{t("agents.editTitle")}</DialogTitle>
            <DialogDescription>
              ID is locked —{" "}
              <code className="rounded bg-muted px-1 py-0.5 font-mono text-xs">
                {editTarget?.id}
              </code>
            </DialogDescription>
          </DialogHeader>
          <div className="min-h-0 space-y-4 overflow-y-auto py-2 pr-1">
            <div className="flex items-start gap-4">
              <button
                type="button"
                onClick={() => editAvatarInput.current?.click()}
                className="group relative flex size-20 shrink-0 items-center justify-center overflow-hidden rounded-full border border-dashed bg-muted/40 transition hover:bg-muted"
                aria-label="Upload avatar"
              >
                {editAvatarPreview ? (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img src={editAvatarPreview} alt="avatar" className="size-full object-cover" />
                ) : editTarget ? (
                  <AgentAvatar agent={editTarget} bust={avatarBust[editTarget.id]} size={80} />
                ) : null}
                <input
                  ref={editAvatarInput}
                  type="file"
                  accept="image/*"
                  className="hidden"
                  onChange={(e) => {
                    const f = e.target.files?.[0] ?? null;
                    setEditAvatar(f);
                    if (editAvatarPreview) URL.revokeObjectURL(editAvatarPreview);
                    setEditAvatarPreview(f ? URL.createObjectURL(f) : null);
                  }}
                />
              </button>
              <div className="flex-1 space-y-2">
                <Label htmlFor="agent-edit-name">{t("agents.nameLabel")}</Label>
                <Input
                  id="agent-edit-name"
                  value={editName}
                  onChange={(e) => {
                    setEditName(e.target.value);
                    setEditError(null);
                  }}
                  placeholder={t("agents.namePlaceholder")}
                />
              </div>
            </div>
            <div className="space-y-2">
              <Label htmlFor="agent-edit-desc">{t("agents.descriptionLabel")}</Label>
              <Textarea
                id="agent-edit-desc"
                value={editDescription}
                onChange={(e) => setEditDescription(e.target.value)}
                  placeholder={t("agents.descriptionPlaceholder")}
                rows={3}
              />
            </div>

            <div className="space-y-3 rounded-lg border border-border p-4">
              <div className="space-y-1">
                <Label className="text-sm font-medium">
                  {t("agents.visibilityLabel")}
                </Label>
                <p className="text-xs text-muted-foreground">
                  {editVisibility === "public"
                    ? t("agents.visibilityPublicHint")
                    : editVisibility === "restricted"
                      ? t("agents.visibilityRestrictedHint")
                      : t("agents.visibilityPrivateHint")}
                </p>
              </div>
              <Select
                value={editVisibility}
                onValueChange={(v) => {
                  if (v === "private" || v === "restricted" || v === "public") {
                    setEditVisibility(v);
                    setEditLinkCopied(false);
                  }
                }}
              >
                <SelectTrigger className="w-full">
                  <SelectValue>
                    {editVisibility === "private" && t("agents.visibilityPrivate")}
                    {editVisibility === "restricted" && t("agents.visibilityRestricted")}
                    {editVisibility === "public" && t("agents.visibilityPublic")}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="private">{t("agents.visibilityPrivate")}</SelectItem>
                  <SelectItem value="restricted">{t("agents.visibilityRestricted")}</SelectItem>
                  <SelectItem value="public">{t("agents.visibilityPublic")}</SelectItem>
                </SelectContent>
              </Select>
              {editVisibility !== "private" && editTarget && (
                <div className="flex gap-2">
                  <Input
                    readOnly
                    value={
                      typeof window !== "undefined"
                        ? absoluteAppURL(`/agents/${editTarget.id}/chat/`)
                        : appPath(`/agents/${editTarget.id}/chat/`)
                    }
                    onFocus={(e) => e.currentTarget.select()}
                    className="font-mono text-xs"
                  />
                  <Button
                    type="button"
                    variant="outline"
                    onClick={async () => {
                      if (!editTarget) return;
                      const url = absoluteAppURL(`/agents/${editTarget.id}/chat/`);
                      if (await copyText(url)) {
                        setEditLinkCopied(true);
                        setTimeout(() => setEditLinkCopied(false), 2000);
                      }
                    }}
                  >
                    {editLinkCopied ? (
                      <>
                        <Check className="h-4 w-4 mr-1.5" />
                        {t("agents.copied")}
                      </>
                    ) : (
                      <>
                        <Copy className="h-4 w-4 mr-1.5" />
                        {t("agents.copyLink")}
                      </>
                    )}
                  </Button>
                </div>
              )}
              {editVisibility === "restricted" && (
                <div className="grid grid-cols-1 md:grid-cols-2 gap-4 border-t border-border pt-4 mt-2">
                  <div className="flex flex-col gap-3 rounded-lg border border-border/50 bg-muted/10 p-4">
                    <div className="flex items-center h-6"><Label className="font-semibold text-foreground">{t("agents.restrictedUsersLabel")}</Label></div>
                    <UserPicker
                      className="space-y-3"
                      selectedIds={editACLUsers}
                      selectedUsersById={knownUsersById}
                      searchTerm={userSearchTerm}
                      searchResults={userSearchResults}
                      searchPlaceholder={t("groups.userSearchPlaceholder")}
                      selectedLabel={t("agents.selectedUsers")}
                      emptySelectedText={t("agents.noRestrictedUsers")}
                      onSearchTermChange={setUserSearchTerm}
                      onAddUser={(user) => {
                        setKnownUsersById((prev) => ({ ...prev, [user.id]: user }));
                        setEditACLUsers((prev) => prev.includes(user.id) ? prev : [...prev, user.id]);
                      }}
                      onRemoveUser={(userId) => setEditACLUsers((prev) => prev.filter((id) => id !== userId))}
                    />
                  </div>
                  
                  <div className="flex flex-col gap-3 rounded-lg border border-border/50 bg-muted/10 p-4 min-h-0">
                    <div className="flex items-center justify-between">
                      <Label className="font-semibold text-foreground">{t("agents.restrictedGroupsLabel")}</Label>
                      <Button variant="ghost" className="h-6 px-2 text-xs text-primary transition-colors hover:bg-primary/10" onClick={() => setGroupDialogOpen(true)}>
                        {t("agents.manageGroups")}
                      </Button>
                    </div>
                    <GroupPicker
                      className="space-y-3"
                      groups={groupSearchResults}
                      selectedGroups={editACLGroups.map((id) => selectedGroupsById[id]).filter((group): group is GroupOption => !!group)}
                      selectedIds={editACLGroups}
                      searchTerm={groupSearchTerm}
                      searchPlaceholder={t("agents.groupSearchPlaceholder")}
                      selectedLabel={t("agents.selectedGroups")}
                      emptySelectedText={t("agents.noSelectedGroups")}
                      emptySearchText={t("agents.noGroups")}
                      onSearchTermChange={setGroupSearchTerm}
                      onAddGroup={(group) => {
                        setSelectedGroupsById((prev) => ({ ...prev, [group.id]: group }));
                        setEditACLGroups((prev) => prev.includes(group.id) ? prev : [...prev, group.id]);
                      }}
                      onRemoveGroup={(groupId) => setEditACLGroups((prev) => prev.filter((id) => id !== groupId))}
                    />
                  </div>
                </div>
              )}
            </div>

            {editError && <p className="text-sm text-destructive">{editError}</p>}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setEditTarget(null)}>
              {t("common.cancel")}
            </Button>
            <Button onClick={handleEdit} disabled={!editName.trim() || saving}>
              {saving ? t("common.saving") : t("common.save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Delete Confirmation */}
      <GroupManagementDialog
        open={groupDialogOpen}
        isAdmin={isAdmin}
        scopeFilter="user"
        onOpenChange={(open) => {
          setGroupDialogOpen(open);
          if (!open) {
            fetchAgents();
            setGroupSearchResults([]);
          }
        }}
      />

      <AlertDialog open={!!deleteId} onOpenChange={() => setDeleteId(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("agents.deleteTitle")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("agents.deleteDescription")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={handleDelete}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            >
              {t("common.delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

    </div>
  );
}
