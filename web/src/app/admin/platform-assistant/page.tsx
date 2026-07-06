"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { BotIcon, CheckIcon, CopyIcon, ExternalLinkIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { Skeleton } from "@/components/ui/skeleton";
import { Badge } from "@/components/ui/badge";
import { GroupPicker } from "@/components/group-picker";
import { UserPicker } from "@/components/user-picker";
import { GroupManagementDialog } from "@/components/group-management-dialog";
import {
  ensurePlatformAssistant,
  getAgentACL,
  getPlatformAssistant,
  patchPlatformAssistant,
  searchGroupOptions,
  searchUsers,
  type AgentACLItem,
  type AgentDetail,
  type GroupOption,
  type UserSummary,
} from "@/lib/api";
import { absoluteAppURL, appPath } from "@/lib/base-path";
import { copyText } from "@/lib/utils";
import { useLocale } from "@/i18n";

type Visibility = "private" | "restricted" | "public";
const PLATFORM_AGENT_ID = "agt_platform_skillrun";

export default function AdminPlatformAssistantPage() {
  const { t } = useLocale();
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [agent, setAgent] = useState<AgentDetail | null>(null);
  const [name, setName] = useState("Platform Assistant");
  const [description, setDescription] = useState("");
  const [visibility, setVisibility] = useState<Visibility>("private");
  const [aclUsers, setAclUsers] = useState<string[]>([]);
  const [aclGroups, setAclGroups] = useState<string[]>([]);
  const [knownUsers, setKnownUsers] = useState<Record<string, UserSummary>>({});
  const [knownGroups, setKnownGroups] = useState<Record<string, GroupOption>>({});
  const [userTerm, setUserTerm] = useState("");
  const [groupTerm, setGroupTerm] = useState("");
  const [userResults, setUserResults] = useState<UserSummary[]>([]);
  const [groupResults, setGroupResults] = useState<GroupOption[]>([]);
  const [groupDialogOpen, setGroupDialogOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const chatPath = `/agents/${PLATFORM_AGENT_ID}/chat/`;
  const selectedGroups = useMemo(
    () => aclGroups.map((id) => knownGroups[id]).filter((g): g is GroupOption => !!g),
    [aclGroups, knownGroups],
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const state = await getPlatformAssistant();
      setAgent(state.agent);
      if (state.agent) {
        setName(state.agent.name || "Platform Assistant");
        setDescription(state.agent.description || "");
        setVisibility((state.agent.visibility || "private") as Visibility);
        const acl = await getAgentACL(state.agent.id).catch(() => ({ acl: [] as AgentACLItem[] }));
        setAclUsers(acl.acl.filter((x) => x.principalType === "user").map((x) => x.principalId));
        setAclGroups(acl.acl.filter((x) => x.principalType === "group").map((x) => x.principalId));
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : t("admin.platformAssistant.loadFailed"));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    load();
  }, [load]);

  useEffect(() => {
    const q = userTerm.trim();
    if (!q) {
      setUserResults([]);
      return;
    }
    let cancelled = false;
    searchUsers(q).then((users) => {
      if (!cancelled) setUserResults(users);
    });
    return () => {
      cancelled = true;
    };
  }, [userTerm]);

  useEffect(() => {
    let cancelled = false;
    searchGroupOptions({ scope: "all", q: groupTerm, limit: 20 }).then((groups) => {
      if (cancelled) return;
      setGroupResults(groups);
      setKnownGroups((prev) => ({ ...prev, ...Object.fromEntries(groups.map((g) => [g.id, g])) }));
    });
    return () => {
      cancelled = true;
    };
  }, [groupTerm, groupDialogOpen]);

  async function initialize() {
    setSaving(true);
    setError(null);
    try {
      const res = await ensurePlatformAssistant("private");
      setAgent(res.agent);
      setName(res.agent.name || "Platform Assistant");
      setDescription(res.agent.description || "");
      setVisibility((res.agent.visibility || "private") as Visibility);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("admin.platformAssistant.saveFailed"));
    } finally {
      setSaving(false);
    }
  }

  async function save() {
    setSaving(true);
    setError(null);
    try {
      const acl = [
        ...aclUsers.map((id) => ({ principalType: "user" as const, principalId: id, permission: "chat" as const })),
        ...aclGroups.map((id) => ({ principalType: "group" as const, principalId: id, permission: "chat" as const })),
      ];
      const res = await patchPlatformAssistant({ name, description, visibility, acl });
      setAgent(res.agent);
      setVisibility((res.agent.visibility || "private") as Visibility);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("admin.platformAssistant.saveFailed"));
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="mx-auto max-w-6xl space-y-6 p-6">
      <div>
        <h2 className="text-2xl font-semibold tracking-tight">{t("admin.platformAssistant.title")}</h2>
        <p className="mt-1 text-sm text-muted-foreground">{t("admin.platformAssistant.subtitle")}</p>
      </div>
      {loading ? (
        <Skeleton className="h-72 w-full" />
      ) : !agent ? (
        <Card>
          <CardHeader><CardTitle>{t("admin.platformAssistant.notInitialized")}</CardTitle></CardHeader>
          <CardContent className="space-y-4">
            <p className="text-sm text-muted-foreground">{t("admin.platformAssistant.notInitializedDesc")}</p>
            {error && <p className="text-sm text-destructive">{error}</p>}
            <Button onClick={initialize} disabled={saving}><BotIcon className="mr-2 size-4" />{t("admin.platformAssistant.initialize")}</Button>
          </CardContent>
        </Card>
      ) : (
        <>
          <Card>
            <CardHeader className="flex flex-row items-center justify-between gap-4">
              <CardTitle>{agent.name || PLATFORM_AGENT_ID}</CardTitle>
              <Badge variant="outline" className="font-mono">{PLATFORM_AGENT_ID}</Badge>
            </CardHeader>
            <CardContent className="space-y-5">
              <div className="grid gap-4 md:grid-cols-2">
                <div className="space-y-2"><Label>{t("agents.nameLabel")}</Label><Input value={name} onChange={(e) => setName(e.target.value)} /></div>
                <div className="space-y-2"><Label>{t("agents.visibilityLabel")}</Label><Select value={visibility} onValueChange={(v) => setVisibility(v as Visibility)}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent><SelectItem value="private">{t("agents.visibilityPrivate")}</SelectItem><SelectItem value="restricted">{t("agents.visibilityRestricted")}</SelectItem><SelectItem value="public">{t("agents.visibilityPublic")}</SelectItem></SelectContent></Select></div>
              </div>
              <div className="space-y-2"><Label>{t("agents.descriptionLabel")}</Label><Textarea rows={3} value={description} onChange={(e) => setDescription(e.target.value)} /></div>
              <div className="flex gap-2">
                <Input readOnly className="font-mono text-xs" value={typeof window !== "undefined" ? absoluteAppURL(chatPath) : appPath(chatPath)} onFocus={(e) => e.currentTarget.select()} />
                <Button variant="outline" onClick={async () => { if (await copyText(absoluteAppURL(chatPath))) setCopied(true); }}><CopyIcon className="mr-2 size-4" />{copied ? t("agents.copied") : t("agents.copyLink")}</Button>
                <Button variant="outline" onClick={() => { window.location.href = appPath(chatPath); }}><ExternalLinkIcon className="mr-2 size-4" />{t("admin.platformAssistant.openChat")}</Button>
              </div>
              {visibility === "restricted" && (
                <div className="grid gap-4 border-t pt-4 md:grid-cols-2">
                  <UserPicker selectedIds={aclUsers} selectedUsersById={knownUsers} searchTerm={userTerm} searchResults={userResults} searchPlaceholder={t("groups.userSearchPlaceholder")} selectedLabel={t("agents.selectedUsers")} emptySelectedText={t("agents.noRestrictedUsers")} onSearchTermChange={setUserTerm} onAddUser={(u) => { setKnownUsers((p) => ({ ...p, [u.id]: u })); setAclUsers((p) => p.includes(u.id) ? p : [...p, u.id]); }} onRemoveUser={(id) => setAclUsers((p) => p.filter((x) => x !== id))} />
                  <div className="space-y-3"><div className="flex items-center justify-between"><Label>{t("agents.restrictedGroupsLabel")}</Label><Button variant="ghost" size="sm" onClick={() => setGroupDialogOpen(true)}>{t("agents.manageGroups")}</Button></div><GroupPicker groups={groupResults} selectedGroups={selectedGroups} selectedIds={aclGroups} searchTerm={groupTerm} searchPlaceholder={t("agents.groupSearchPlaceholder")} selectedLabel={t("agents.selectedGroups")} emptySelectedText={t("agents.noSelectedGroups")} emptySearchText={t("agents.noGroups")} onSearchTermChange={setGroupTerm} onAddGroup={(g) => { setKnownGroups((p) => ({ ...p, [g.id]: g })); setAclGroups((p) => p.includes(g.id) ? p : [...p, g.id]); }} onRemoveGroup={(id) => setAclGroups((p) => p.filter((x) => x !== id))} /></div>
                </div>
              )}
              {error && <p className="text-sm text-destructive">{error}</p>}
              <div className="flex justify-end"><Button onClick={save} disabled={saving || !name.trim()}><CheckIcon className="mr-2 size-4" />{saving ? t("common.saving") : t("common.save")}</Button></div>
            </CardContent>
          </Card>
          <GroupManagementDialog open={groupDialogOpen} isAdmin scopeFilter="system" onOpenChange={setGroupDialogOpen} />
        </>
      )}
    </div>
  );
}
