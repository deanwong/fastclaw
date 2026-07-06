"use client";

import { useEffect, useState, useRef } from "react";
import { Plus, Trash2, Users, Loader2, Search, UserPlus, X } from "lucide-react";
import { useLocale } from "@/i18n";
import {
  createGroup,
  deleteGroup,
  getGroupDetail,
  listGroupsPage,
  searchUsers,
  updateGroup,
  type GroupDetail,
  type GroupSummary,
  type UserSummary,
} from "@/lib/api";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Badge } from "@/components/ui/badge";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";

export function GroupManagementDialog({
  open,
  isAdmin = false,
  scopeFilter,
  embedded = false,
  onOpenChange,
}: {
  open: boolean;
  isAdmin?: boolean;
  scopeFilter?: "user" | "system";
  embedded?: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useLocale();
  const [groups, setGroups] = useState<GroupSummary[]>([]);
  const [groupDetailsById, setGroupDetailsById] = useState<Record<string, GroupDetail>>({});
  const [activeGroupId, setActiveGroupId] = useState<string | null>(null);
  const [groupQuery, setGroupQuery] = useState("");
  const [groupOffset, setGroupOffset] = useState(0);
  const [groupTotal, setGroupTotal] = useState(0);
  const [groupHasMore, setGroupHasMore] = useState(false);
  
  // Draft state
  const [draftName, setDraftName] = useState("");
  const [draftScope, setDraftScope] = useState<"user" | "system">("user");
  const [draftMemberIds, setDraftMemberIds] = useState<string[]>([]);
  
  // Local Filtering
  const [memberFilter, setMemberFilter] = useState("");
  
  // Global Search (for adding)
  const [addSearchTerm, setAddSearchTerm] = useState("");
  const [addSearchResults, setAddSearchResults] = useState<UserSummary[]>([]);
  const [showAddDropdown, setShowAddDropdown] = useState(false);
  const addDropdownRef = useRef<HTMLDivElement>(null);
  
  // Cache / Search
  const [knownUsersById, setKnownUsersById] = useState<Record<string, UserSummary>>({});
  
  const [loading, setLoading] = useState(false);
  const [detailLoading, setDetailLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  
  const [deleteTarget, setDeleteTarget] = useState<GroupSummary | null>(null);

  const pageSize = 20;
  const effectiveDraftScope = scopeFilter || draftScope;

  const isNew = activeGroupId === "NEW";
  const activeGroup = activeGroupId && activeGroupId !== "NEW"
    ? groups.find((x) => x.id === activeGroupId) || null
    : null;
  const activeGroupDetail = activeGroupId && activeGroupId !== "NEW"
    ? groupDetailsById[activeGroupId] || null
    : null;
  const activeScope = isNew ? effectiveDraftScope : (activeGroup?.scope || "user");
  const readOnlySystemGroup = activeScope === "system" && !isAdmin;

  const refresh = async () => {
    setLoading(true);
    const page = await listGroupsPage({
      scope: scopeFilter || "all",
      q: groupQuery.trim() || undefined,
      limit: pageSize,
      offset: groupOffset,
    }).catch(() => ({ groups: [] as GroupSummary[], total: 0, limit: pageSize, offset: groupOffset, hasMore: false }));
    setGroups(page.groups);
    setGroupTotal(page.total);
    setGroupHasMore(page.hasMore);
    setGroupDetailsById((prev) => {
      const next: Record<string, GroupDetail> = {};
      for (const group of page.groups) {
        if (prev[group.id]) next[group.id] = prev[group.id];
      }
      return next;
    });
    setLoading(false);
  };

  useEffect(() => {
    if (open || embedded) {
      refresh();
      setActiveGroupId(null);
      setError("");
      setDraftScope(scopeFilter || "user");
    }
  }, [embedded, open, scopeFilter, groupOffset, groupQuery]);

  useEffect(() => {
    setGroupOffset(0);
  }, [groupQuery, scopeFilter]);

  useEffect(() => {
    if (!embedded || activeGroupId || groups.length === 0) return;
    setActiveGroupId(groups[0].id);
  }, [activeGroupId, embedded, groups]);

  useEffect(() => {
    if (activeGroupId === "NEW") {
      setDraftName("");
      setDraftScope(scopeFilter || "user");
      setDraftMemberIds([]);
      setMemberFilter("");
      setAddSearchTerm("");
      setError("");
    } else if (activeGroupId) {
      const g = activeGroupDetail;
      if (g) {
        setDraftName(g.name);
        setDraftScope(g.scope);
        setDraftMemberIds(g.members);
        setKnownUsersById(prev => ({
          ...prev,
          ...Object.fromEntries(g.memberUsers.map(user => [user.id, user]))
        }));
        setMemberFilter("");
        setAddSearchTerm("");
        setError("");
      }
    }
  }, [activeGroupDetail, activeGroupId]);

  useEffect(() => {
    if (!activeGroupId || activeGroupId === "NEW" || groupDetailsById[activeGroupId]) return;
    let aborted = false;
    setDetailLoading(true);
    getGroupDetail(activeGroupId)
      .then((group) => {
        if (aborted || !group) return;
        setGroupDetailsById((prev) => ({ ...prev, [group.id]: group }));
        setKnownUsersById(prev => ({
          ...prev,
          ...Object.fromEntries(group.memberUsers.map(user => [user.id, user])),
        }));
      })
      .catch(() => {})
      .finally(() => {
        if (!aborted) setDetailLoading(false);
      });
    return () => {
      aborted = true;
    };
  }, [activeGroupId, groupDetailsById]);

  // Click outside to close dropdown
  useEffect(() => {
    function handleClickOutside(event: MouseEvent) {
      if (addDropdownRef.current && !addDropdownRef.current.contains(event.target as Node)) {
        setShowAddDropdown(false);
      }
    }
    document.addEventListener("mousedown", handleClickOutside);
    return () => document.removeEventListener("mousedown", handleClickOutside);
  }, []);

  useEffect(() => {
    if (!addSearchTerm.trim()) {
      setAddSearchResults([]);
      setShowAddDropdown(false);
      return;
    }
    let aborted = false;
    searchUsers(addSearchTerm).then(rows => {
      if (aborted) return;
      setAddSearchResults(rows);
      setShowAddDropdown(true);
      setKnownUsersById(prev => ({
        ...prev,
        ...Object.fromEntries(rows.map(r => [r.id, r]))
      }));
    }).catch(() => {});
    return () => { aborted = true; };
  }, [addSearchTerm]);

  const handleSave = async () => {
    const newName = draftName.trim();
    if (!newName) return;
    if (groups.some(g => g.name === newName && g.id !== activeGroupId && g.scope === effectiveDraftScope)) {
      setError(t("groups.duplicateNameError") || "A group with this name already exists");
      return;
    }
    if (effectiveDraftScope === "system" && !isAdmin) {
      setError("Only super admins can manage system groups");
      return;
    }
    setSaving(true);
    setError("");
    if (isNew) {
      const resp = await createGroup({ scope: effectiveDraftScope, name: draftName.trim(), members: draftMemberIds });
      if (resp?.error) {
        setError(resp.error);
      } else {
        await refresh();
        setActiveGroupId(null);
      }
    } else {
      const resp = await updateGroup(activeGroupId!, { name: draftName.trim(), members: draftMemberIds });
      if (resp?.error) {
        setError(resp.error);
      } else {
        setGroupDetailsById((prev) => {
          const next = { ...prev };
          delete next[activeGroupId!];
          return next;
        });
        await refresh();
      }
    }
    setSaving(false);
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    if (deleteTarget.scope === "system" && !isAdmin) {
      setError("Only super admins can manage system groups");
      setDeleteTarget(null);
      return;
    }
    setSaving(true);
    const resp = await deleteGroup(deleteTarget.id);
    if (resp?.error) {
      setError(resp.error);
    } else {
      setDeleteTarget(null);
      if (activeGroupId === deleteTarget.id) setActiveGroupId(null);
      await refresh();
    }
    setSaving(false);
  };

  const hasChanges = () => {
    if (isNew) return draftName.trim().length > 0 || draftMemberIds.length > 0;
    const g = activeGroupDetail;
    if (!g) return false;
    if (g.scope === "system" && !isAdmin) return false;
    if (g.name !== draftName) return true;
    if (g.members.length !== draftMemberIds.length) return true;
    const currentSet = new Set(g.members);
    return !draftMemberIds.every(id => currentSet.has(id));
  };

  const handleAddMember = (user: UserSummary) => {
    setKnownUsersById(p => ({ ...p, [user.id]: user }));
    setDraftMemberIds(p => p.includes(user.id) ? p : [...p, user.id]);
    setAddSearchTerm("");
    setShowAddDropdown(false);
  };

  const filteredMembers = draftMemberIds.filter(id => {
    if (!memberFilter.trim()) return true;
    const q = memberFilter.toLowerCase();
    const u = knownUsersById[id];
    if (!u) return id.toLowerCase().includes(q);
    return (
      id.toLowerCase().includes(q) ||
      u.username.toLowerCase().includes(q) ||
      u.email.toLowerCase().includes(q) ||
      (u.displayName || "").toLowerCase().includes(q)
    );
  });

  const panel = (
    <>
      <div className={embedded ? "flex h-full min-h-0" : "flex flex-1 h-full max-h-full min-h-0"}>
        {/* Sidebar */}
        <div className="w-[260px] bg-muted/5 border-r border-border flex flex-col">
          <div className="px-5 border-b border-border bg-background flex items-center h-[64px] shrink-0">
            <div className="flex w-full items-center gap-3">
              <h2 className="min-w-0 flex-1 text-lg font-semibold tracking-tight">{t("groups.title")}</h2>
              <div className="relative w-[140px]">
                <Search className="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
                <Input
                  value={groupQuery}
                  onChange={(e) => setGroupQuery(e.target.value)}
                  placeholder={t("common.search") || "Search"}
                  className="h-8 pl-8 text-xs"
                />
              </div>
            </div>
          </div>
          
          <ScrollArea className="flex-1 px-3 py-3">
            <div className="space-y-1">
              {groups.map(g => (
                <button
                  key={g.id}
                  onClick={() => setActiveGroupId(g.id)}
                  className={`w-full flex items-center justify-between px-3 py-2.5 text-sm rounded-lg transition-all ${
                    activeGroupId === g.id
                      ? "bg-primary text-primary-foreground shadow-sm font-medium"
                      : "hover:bg-muted text-muted-foreground hover:text-foreground"
                  }`}
                >
                  <span className="truncate pr-2 font-medium">{g.name}</span>
                  <span className="flex shrink-0 items-center gap-1">
                    {g.scope === "system" && (
                      <Badge variant={activeGroupId === g.id ? "secondary" : "outline"} className={`text-[10px] h-5 px-1.5 ${activeGroupId === g.id ? "bg-primary-foreground/20 text-primary-foreground hover:bg-primary-foreground/20" : "bg-background"}`}>
                        system
                      </Badge>
                    )}
                    <Badge variant={activeGroupId === g.id ? "secondary" : "outline"} className={`font-mono text-[10px] h-5 px-1.5 ${activeGroupId === g.id ? "bg-primary-foreground/20 text-primary-foreground hover:bg-primary-foreground/20" : "bg-background"}`}>
                      {g.memberCount}
                    </Badge>
                  </span>
                </button>
              ))}
              {groups.length === 0 && !loading && (
                <div className="flex flex-col items-center justify-center p-8 text-center opacity-70">
                  <Users className="h-6 w-6 mb-3 text-muted-foreground" />
                  <p className="text-sm text-muted-foreground">
                    {t("groups.empty")}
                  </p>
                </div>
              )}
            </div>
          </ScrollArea>
          
          <div className="p-4 border-t border-border bg-background">
            <div className="mb-3 flex items-center justify-between text-xs text-muted-foreground">
              <span>{groupTotal}</span>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="h-7 px-2"
                  disabled={groupOffset === 0 || loading}
                  onClick={() => setGroupOffset((prev) => Math.max(0, prev - pageSize))}
                >
                  Prev
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="h-7 px-2"
                  disabled={!groupHasMore || loading}
                  onClick={() => setGroupOffset((prev) => prev + pageSize)}
                >
                  Next
                </Button>
              </div>
            </div>
            <Button 
              variant="default"
              className="w-full shadow-sm" 
              onClick={() => setActiveGroupId("NEW")}
              disabled={scopeFilter === "system" && !isAdmin}
            >
              <Plus className="mr-2 h-4 w-4" />
              {t("groups.newGroup")}
            </Button>
          </div>
        </div>

        {/* Right Pane */}
        <div className="flex-1 flex flex-col bg-background relative min-w-0">
          {!activeGroupId ? (
            <div className="flex-1 flex flex-col items-center justify-center text-muted-foreground bg-muted/5">
              <div className="h-16 w-16 rounded-full border border-dashed border-muted-foreground/30 flex items-center justify-center mb-6 bg-background">
                <Users className="h-6 w-6 opacity-40 text-primary" />
              </div>
              <h3 className="text-base font-medium text-foreground">{t("groups.empty")}</h3>
            </div>
          ) : (
            <>
              <div className="px-6 border-b border-border flex items-center justify-between shrink-0 h-[64px] bg-background">
                <h3 className="font-semibold text-lg tracking-tight truncate flex-1">
                  {isNew ? t("groups.newGroup") : draftName || t("common.edit")}
                </h3>
                {!isNew && (activeGroup?.scope !== "system" || isAdmin) && (
                  <Button 
                    variant="ghost" 
                    size="sm" 
                    className="text-destructive hover:bg-destructive/10 hover:text-destructive shrink-0 ml-4"
                    onClick={() => setDeleteTarget(groups.find(g => g.id === activeGroupId)!)}
                  >
                    <Trash2 className="h-4 w-4 mr-2" />
                    {t("common.delete")}
                  </Button>
                )}
              </div>
              
                <div className="flex-1 flex flex-col p-6 gap-6 min-h-0">
                {detailLoading && !isNew && (
                  <div className="px-4 py-3 rounded-lg bg-muted/40 border border-border text-sm text-muted-foreground shrink-0">
                    {t("common.loading")}
                  </div>
                )}
                {error && (
                  <div className="px-4 py-3 rounded-lg bg-destructive/10 border border-destructive/20 text-destructive text-sm font-medium flex items-center shrink-0">
                    <div className="h-2 w-2 rounded-full bg-destructive mr-3 animate-pulse" />
                    {error}
                  </div>
                )}
                
                <div className="flex items-center gap-4 bg-muted/30 p-4 rounded-xl border border-border/50 shrink-0">
                  {isNew && isAdmin && !scopeFilter && (
                    <Select value={draftScope} onValueChange={(value) => setDraftScope(value as "user" | "system")}>
                      <SelectTrigger className="w-[150px] bg-background">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="user">User</SelectItem>
                        <SelectItem value="system">System</SelectItem>
                      </SelectContent>
                    </Select>
                  )}
                  <Input
                    value={draftName}
                    onChange={e => setDraftName(e.target.value)}
                    placeholder={t("groups.namePlaceholder")}
                    className="flex-1 h-9 text-sm bg-background"
                    disabled={readOnlySystemGroup}
                  />
                  {isNew && scopeFilter === "system" && (
                    <Badge variant="outline" className="h-8 px-3 bg-background">system</Badge>
                  )}
                  {!isNew && activeScope === "system" && (
                    <Badge variant="outline" className="h-8 px-3 bg-background">system</Badge>
                  )}
                  {!isNew && (
                    <div className="flex flex-col text-right pr-2">
                      <span className="text-[10px] text-muted-foreground uppercase tracking-wider font-semibold">Group ID</span>
                      <span className="font-mono text-sm text-foreground/80">{activeGroupId}</span>
                    </div>
                  )}
                </div>
                
                <div className="flex items-center justify-between gap-4 shrink-0">
                  <div className="relative w-full max-w-[400px]" ref={addDropdownRef}>
                    <div className="relative">
                      <UserPlus className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-primary/70" />
                      <Input
                        placeholder={t("groups.searchAdd") || "Search global directory..."}
                        value={addSearchTerm}
                        onChange={e => setAddSearchTerm(e.target.value)}
                        className="pl-9 h-9 border-primary/30 focus-visible:ring-primary/40 bg-primary/5"
                        disabled={readOnlySystemGroup}
                      />
                      {addSearchTerm && (
                        <button 
                          onClick={() => { setAddSearchTerm(""); setShowAddDropdown(false); }}
                          disabled={readOnlySystemGroup}
                          className="absolute right-3 top-1/2 -translate-y-1/2 opacity-50 hover:opacity-100"
                        >
                          <X className="h-4 w-4" />
                        </button>
                      )}
                    </div>
                    
                    {showAddDropdown && addSearchResults.length > 0 && (
                      <div className="absolute top-[calc(100%+4px)] left-0 right-0 z-50 rounded-lg border border-border bg-popover shadow-xl overflow-hidden animate-in fade-in slide-in-from-top-2">
                        <div className="max-h-[280px] overflow-y-auto p-1">
                          {addSearchResults.map(user => {
                            const isSelected = draftMemberIds.includes(user.id);
                            return (
                              <button
                                key={user.id}
                                disabled={isSelected || readOnlySystemGroup}
                                onClick={() => handleAddMember(user)}
                                className={`w-full flex items-center justify-between p-2 rounded-md text-left transition-colors ${
                                  isSelected ? "opacity-50 cursor-default bg-muted/50" : "hover:bg-muted cursor-pointer"
                                }`}
                              >
                                <div className="min-w-0 pr-4">
                                  <div className="font-medium text-sm truncate flex items-center gap-2">
                                    {user.displayName || user.username}
                                    {isSelected && <Badge variant="secondary" className="h-5 text-[10px]">{t("groups.added") || "Added"}</Badge>}
                                  </div>
                                  <div className="text-xs text-muted-foreground truncate mt-0.5 flex items-center gap-2">
                                    {user.username} <span className="opacity-50">•</span> {user.email}
                                  </div>
                                </div>
                                {!isSelected && <Plus className="h-4 w-4 text-primary shrink-0 opacity-0 group-hover:opacity-100 transition-opacity" />}
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    )}
                  </div>
                  
                  <div className="relative w-full max-w-[280px] ml-auto">
                    <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                    <Input 
                      placeholder={t("groups.filterMembers") || "Filter..."}
                      value={memberFilter}
                      onChange={e => setMemberFilter(e.target.value)}
                      className="pl-9 h-9 border-border bg-background"
                    />
                  </div>
                </div>
                
                <div className="flex-1 flex flex-col border border-border rounded-xl bg-card overflow-hidden shadow-sm min-h-0">
                  <div className="bg-muted/40 grid grid-cols-12 gap-4 px-5 py-2.5 border-b border-border text-[11px] font-semibold text-muted-foreground uppercase tracking-wider shrink-0">
                    <div className="col-span-4">{t("groups.tableName") || "NAME"}</div>
                    <div className="col-span-3">{t("groups.tableUsername") || "USERNAME"}</div>
                    <div className="col-span-4">{t("groups.tableEmail") || "EMAIL"}</div>
                    <div className="col-span-1 text-right">{t("groups.tableAction") || "ACTION"}</div>
                  </div>
                  
                  <div className="flex-1 overflow-y-auto min-h-0 relative">
                    {filteredMembers.length === 0 ? (
                      <div className="absolute inset-0 flex flex-col items-center justify-center p-8 text-center text-muted-foreground animate-in fade-in">
                        <Users className="h-8 w-8 mb-4 opacity-20" />
                        {memberFilter ? (
                          <p className="text-sm">{t("groups.noMatchFilter").replace("{0}", memberFilter)}</p>
                        ) : (
                          <p className="text-sm">{t("groups.emptyMembers")}</p>
                        )}
                      </div>
                    ) : (
                      <div className="divide-y divide-border/50">
                        {filteredMembers.map(id => {
                          const u = knownUsersById[id] || { id, username: "Unknown", email: "Unknown", displayName: "" };
                          return (
                            <div key={id} className="grid grid-cols-12 gap-4 px-5 py-3 items-center hover:bg-muted/30 transition-colors group">
                              <div className="col-span-4 flex flex-col min-w-0">
                                <span className="text-sm font-medium text-foreground truncate">{u.displayName || u.username}</span>
                                {!u.displayName && <span className="text-[10px] text-muted-foreground uppercase mt-0.5 tracking-wider font-mono truncate">{id.substring(0,8)}</span>}
                              </div>
                              <div className="col-span-3 text-sm text-foreground/80 truncate">
                                {u.username}
                              </div>
                              <div className="col-span-4 text-sm text-muted-foreground truncate">
                                {u.email}
                              </div>
                              <div className="col-span-1 flex justify-end">
                                <Button
                                  variant="ghost"
                                  size="icon"
                                  className="h-7 w-7 text-muted-foreground opacity-0 group-hover:opacity-100 hover:text-destructive hover:bg-destructive/10 transition-all"
                                  onClick={() => setDraftMemberIds(p => p.filter(x => x !== id))}
                                  disabled={readOnlySystemGroup}
                                >
                                  <X className="h-4 w-4" />
                                </Button>
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    )}
                  </div>
                </div>
                
              </div>
              
              <div className="px-6 py-4 border-t border-border flex justify-end gap-3 bg-muted/5 shrink-0">
                {!embedded && (
                  <Button variant="ghost" className="px-6" onClick={() => setActiveGroupId(null)}>
                    {t("common.cancel")}
                  </Button>
                )}
                <Button 
                  className="px-8 font-medium shadow-sm transition-all"
                  onClick={handleSave} 
                  disabled={saving || readOnlySystemGroup || !hasChanges() || !draftName.trim()}
                >
                  {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
                  {t("common.save")}
                </Button>
              </div>
            </>
          )}
        </div>
      </div>
    </>
  );

  const deleteDialog = (
    <AlertDialog open={!!deleteTarget} onOpenChange={(o) => !o && setDeleteTarget(null)}>
      <AlertDialogContent className="max-w-md">
        <AlertDialogHeader>
          <AlertDialogTitle className="text-xl">{t("groups.deleteTitle")}</AlertDialogTitle>
          <AlertDialogDescription className="text-base pt-2">
            {t("groups.deleteDescription")}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter className="mt-6">
          <AlertDialogCancel className="w-24">{t("common.cancel")}</AlertDialogCancel>
          <AlertDialogAction onClick={handleDelete} className="bg-destructive text-destructive-foreground hover:bg-destructive/90 w-24">
            {t("common.delete")}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );

  if (embedded) {
    return (
      <>
        <div className="h-[calc(100vh-180px)] min-h-[620px] rounded-lg border border-border bg-card overflow-hidden">
          {panel}
        </div>
        {deleteDialog}
      </>
    );
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[950px] w-[95vw] h-[85vh] max-h-[750px] p-0 overflow-hidden flex flex-col antialiased">
        <DialogTitle className="sr-only">{t("groups.title")}</DialogTitle>
        {panel}
      </DialogContent>
      {deleteDialog}
    </Dialog>
  );
}
