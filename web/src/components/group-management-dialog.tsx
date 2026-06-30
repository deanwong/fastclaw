"use client";

import { useEffect, useState, useRef } from "react";
import { Plus, Trash2, Users, Loader2, Search, UserPlus, X } from "lucide-react";
import { useLocale } from "@/i18n";
import {
  createGroup,
  deleteGroup,
  listGroups,
  searchUsers,
  updateGroup,
  type GroupDetail,
  type UserSummary,
} from "@/lib/api";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Badge } from "@/components/ui/badge";

export function GroupManagementDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useLocale();
  const [groups, setGroups] = useState<GroupDetail[]>([]);
  const [activeGroupId, setActiveGroupId] = useState<string | null>(null);
  
  // Draft state
  const [draftName, setDraftName] = useState("");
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
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  
  const [deleteTarget, setDeleteTarget] = useState<GroupDetail | null>(null);

  const isNew = activeGroupId === "NEW";

  const refresh = async () => {
    setLoading(true);
    const rows = await listGroups().catch(() => []);
    setGroups(rows);
    setKnownUsersById(prev => ({
      ...prev,
      ...Object.fromEntries(
        rows.flatMap(group => (group.memberUsers || []).map(user => [user.id, user]))
      )
    }));
    setLoading(false);
  };

  useEffect(() => {
    if (open) {
      refresh();
      setActiveGroupId(null);
      setError("");
    }
  }, [open]);

  useEffect(() => {
    if (activeGroupId === "NEW") {
      setDraftName("");
      setDraftMemberIds([]);
      setMemberFilter("");
      setAddSearchTerm("");
      setError("");
    } else if (activeGroupId) {
      const g = groups.find((x) => x.id === activeGroupId);
      if (g) {
        setDraftName(g.name);
        setDraftMemberIds(g.members || []);
        setKnownUsersById(prev => ({
          ...prev,
          ...Object.fromEntries((g.memberUsers || []).map(user => [user.id, user]))
        }));
        setMemberFilter("");
        setAddSearchTerm("");
        setError("");
      }
    }
  }, [activeGroupId, groups]);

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
    if (groups.some(g => g.name === newName && g.id !== activeGroupId)) {
      setError(t("groups.duplicateNameError") || "A group with this name already exists");
      return;
    }
    setSaving(true);
    setError("");
    if (isNew) {
      const resp = await createGroup({ name: draftName.trim(), members: draftMemberIds });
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
        await refresh();
      }
    }
    setSaving(false);
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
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
    const g = groups.find(x => x.id === activeGroupId);
    if (!g) return false;
    if (g.name !== draftName) return true;
    if ((g.members?.length || 0) !== draftMemberIds.length) return true;
    const currentSet = new Set(g.members || []);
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

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[950px] w-[95vw] h-[85vh] max-h-[750px] p-0 overflow-hidden flex flex-col antialiased">
        <DialogTitle className="sr-only">{t("groups.title")}</DialogTitle>
        <div className="flex flex-1 h-full max-h-full min-h-0">
          {/* Sidebar */}
          <div className="w-[260px] bg-muted/5 border-r border-border flex flex-col">
            <div className="px-5 border-b border-border bg-background flex items-center h-[64px] shrink-0">
              <h2 className="text-lg font-semibold tracking-tight">{t("groups.title")}</h2>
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
                    <Badge variant={activeGroupId === g.id ? "secondary" : "outline"} className={`font-mono text-[10px] h-5 px-1.5 ${activeGroupId === g.id ? "bg-primary-foreground/20 text-primary-foreground hover:bg-primary-foreground/20" : "bg-background"}`}>
                      {(g.members || []).length}
                    </Badge>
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
              <Button 
                variant="default"
                className="w-full shadow-sm" 
                onClick={() => setActiveGroupId("NEW")}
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
                {/* Header aligned exactly to standard 64px height */}
                <div className="px-6 border-b border-border flex items-center justify-between shrink-0 h-[64px] bg-background">
                  <h3 className="font-semibold text-lg tracking-tight truncate flex-1">
                    {isNew ? t("groups.newGroup") : draftName || t("common.edit")}
                  </h3>
                  {!isNew && (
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
                
                {/* Body */}
                <div className="flex-1 flex flex-col p-6 gap-6 min-h-0">
                  {error && (
                    <div className="px-4 py-3 rounded-lg bg-destructive/10 border border-destructive/20 text-destructive text-sm font-medium flex items-center shrink-0">
                      <div className="h-2 w-2 rounded-full bg-destructive mr-3 animate-pulse" />
                      {error}
                    </div>
                  )}
                  
                  {/* Name Input */}
                  <div className="flex items-center gap-4 bg-muted/30 p-4 rounded-xl border border-border/50 shrink-0">
                    <Input
                      value={draftName}
                      onChange={e => setDraftName(e.target.value)}
                      placeholder={t("groups.namePlaceholder")}
                      className="flex-1 h-9 text-sm bg-background"
                    />
                    {!isNew && (
                      <div className="flex flex-col text-right pr-2">
                        <span className="text-[10px] text-muted-foreground uppercase tracking-wider font-semibold">Group ID</span>
                        <span className="font-mono text-sm text-foreground/80">{activeGroupId}</span>
                      </div>
                    )}
                  </div>
                  
                  {/* Tools Row */}
                  <div className="flex items-center justify-between gap-4 shrink-0">
                    {/* Add (Search Global) - Left aligned */}
                    <div className="relative w-full max-w-[400px]" ref={addDropdownRef}>
                      <div className="relative">
                        <UserPlus className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-primary/70" />
                        <Input
                          placeholder={t("groups.searchAdd") || "Search global directory..."}
                          value={addSearchTerm}
                          onChange={e => setAddSearchTerm(e.target.value)}
                          className="pl-9 h-9 border-primary/30 focus-visible:ring-primary/40 bg-primary/5"
                        />
                        {addSearchTerm && (
                          <button 
                            onClick={() => { setAddSearchTerm(""); setShowAddDropdown(false); }}
                            className="absolute right-3 top-1/2 -translate-y-1/2 opacity-50 hover:opacity-100"
                          >
                            <X className="h-4 w-4" />
                          </button>
                        )}
                      </div>
                      
                      {/* Dropdown Results (Now breaks out freely) */}
                      {showAddDropdown && addSearchResults.length > 0 && (
                        <div className="absolute top-[calc(100%+4px)] left-0 right-0 z-50 rounded-lg border border-border bg-popover shadow-xl overflow-hidden animate-in fade-in slide-in-from-top-2">
                          <div className="max-h-[280px] overflow-y-auto p-1">
                            {addSearchResults.map(user => {
                              const isSelected = draftMemberIds.includes(user.id);
                              return (
                                <button
                                  key={user.id}
                                  disabled={isSelected}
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
                    
                    {/* Filter (Local) - Right aligned */}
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
                  
                  {/* Member Table */}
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
                
                {/* Footer Footer Footer */}
                <div className="px-6 py-4 border-t border-border flex justify-end gap-3 bg-muted/5 shrink-0">
                  <Button variant="ghost" className="px-6" onClick={() => setActiveGroupId(null)}>
                    {t("common.cancel")}
                  </Button>
                  <Button 
                    className="px-8 font-medium shadow-sm transition-all"
                    onClick={handleSave} 
                    disabled={saving || !hasChanges() || !draftName.trim()}
                  >
                    {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
                    {t("common.save")}
                  </Button>
                </div>
              </>
            )}
          </div>
        </div>
      </DialogContent>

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
    </Dialog>
  );
}
