"use client";

import { useEffect, useState } from "react";
import { Plus, Trash2, Users } from "lucide-react";

import {
  createGroup,
  deleteGroup,
  listGroups,
  searchUsers,
  updateGroup,
  type GroupDetail,
  type UserSummary,
} from "@/lib/api";
import { useLocale } from "@/i18n";
import { UserPicker } from "@/components/user-picker";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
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
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

type GroupMemberDraft = {
  name: string;
  memberIds: string[];
  searchTerm: string;
};

function equalIDs(a: string[], b: string[]) {
  if (a.length !== b.length) return false;
  return a.every((value, index) => value === b[index]);
}

export default function GroupsPage() {
  const { t } = useLocale();
  const [groups, setGroups] = useState<GroupDetail[]>([]);
  const [groupDrafts, setGroupDrafts] = useState<Record<string, GroupMemberDraft>>({});
  const [knownUsersById, setKnownUsersById] = useState<Record<string, UserSummary>>({});
  const [searchResultsByGroup, setSearchResultsByGroup] = useState<Record<string, UserSummary[]>>({});
  const [loading, setLoading] = useState(true);
  const [savingGroupId, setSavingGroupId] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [error, setError] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<GroupDetail | null>(null);
  const [name, setName] = useState("");
  const [newMemberIds, setNewMemberIds] = useState<string[]>([]);
  const [createSearchTerm, setCreateSearchTerm] = useState("");
  const [createSearchResults, setCreateSearchResults] = useState<UserSummary[]>([]);

  async function refresh() {
    setLoading(true);
    setError("");
    const rows = await listGroups().catch(() => [] as GroupDetail[]);
    setGroups(rows);
    setGroupDrafts((prev) =>
      Object.fromEntries(
        rows.map((group) => [
          group.id,
          prev[group.id] || {
            name: group.name,
            memberIds: group.members || [],
            searchTerm: "",
          },
        ]),
      ),
    );
    setLoading(false);
  }

  useEffect(() => {
    refresh();
  }, []);

  useEffect(() => {
    if (!createSearchTerm.trim()) {
      setCreateSearchResults([]);
      return;
    }
    let aborted = false;
    searchUsers(createSearchTerm)
      .then((rows) => {
        if (aborted) return;
        setCreateSearchResults(rows);
        setKnownUsersById((prev) => ({
          ...prev,
          ...Object.fromEntries(rows.map((user) => [user.id, user])),
        }));
      })
      .catch(() => {
        if (!aborted) setCreateSearchResults([]);
      });
    return () => {
      aborted = true;
    };
  }, [createSearchTerm]);

  useEffect(() => {
    const controllers = Object.entries(groupDrafts)
      .filter(([, draft]) => draft.searchTerm.trim())
      .map(([groupId, draft]) => {
        let aborted = false;
        searchUsers(draft.searchTerm)
          .then((rows) => {
            if (aborted) return;
            setSearchResultsByGroup((prev) => ({ ...prev, [groupId]: rows }));
            setKnownUsersById((prev) => ({
              ...prev,
              ...Object.fromEntries(rows.map((user) => [user.id, user])),
            }));
          })
          .catch(() => {
            if (!aborted) {
              setSearchResultsByGroup((prev) => ({ ...prev, [groupId]: [] }));
            }
          });
        return () => {
          aborted = true;
        };
      });
    return () => {
      controllers.forEach((cleanup) => cleanup());
    };
  }, [groupDrafts]);

  const resetCreateState = () => {
    setName("");
    setNewMemberIds([]);
    setCreateSearchTerm("");
    setCreateSearchResults([]);
  };

  const handleCreate = async () => {
    if (!name.trim()) return;
    setCreating(true);
    setError("");
    const resp = await createGroup({
      name: name.trim(),
      members: newMemberIds,
    });
    if (resp?.error) {
      setError(resp.error || "Failed to create group");
      setCreating(false);
      return;
    }
    setCreating(false);
    setCreateOpen(false);
    resetCreateState();
    refresh();
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    setSavingGroupId(deleteTarget.id);
    setError("");
    const resp = await deleteGroup(deleteTarget.id);
    if (resp?.error) setError(resp.error || "Failed to delete group");
    setSavingGroupId(null);
    setDeleteTarget(null);
    refresh();
  };

  const saveGroup = async (groupId: string) => {
    const group = groups.find((row) => row.id === groupId);
    const draft = groupDrafts[groupId];
    if (!group || !draft || !draft.name.trim()) return;
    setSavingGroupId(groupId);
    setError("");
    const resp = await updateGroup(groupId, {
      name: draft.name.trim(),
      members: draft.memberIds,
    });
    if (resp?.error) {
      setError(resp.error || "Failed to update group");
    } else {
      setGroups((prev) =>
        prev.map((row) =>
          row.id === groupId
            ? { ...row, name: draft.name.trim(), members: draft.memberIds }
            : row,
        ),
      );
    }
    setSavingGroupId(null);
  };

  return (
    <div className="mx-auto max-w-5xl space-y-6 p-6">
      <div className="flex items-center justify-between">
        <div>
          <h2 className="text-2xl font-semibold tracking-tight">{t("groups.title")}</h2>
          <p className="mt-1 text-sm text-muted-foreground">{t("groups.subtitle")}</p>
        </div>
        <Button onClick={() => setCreateOpen(true)}>
          <Plus className="mr-2 h-4 w-4" />
          {t("groups.newGroup")}
        </Button>
      </div>

      {error && (
        <Card className="border-destructive/40 bg-destructive/5">
          <CardContent className="pt-6">
            <p className="text-sm text-destructive">{error}</p>
          </CardContent>
        </Card>
      )}

      {loading ? (
        <Card>
          <CardContent className="pt-6">
            <p className="text-sm text-muted-foreground">{t("common.loading")}</p>
          </CardContent>
        </Card>
      ) : groups.length === 0 ? (
        <div className="rounded-lg border border-border bg-card">
          <div className="flex flex-col items-center justify-center py-16">
            <div className="mb-4 flex h-14 w-14 items-center justify-center rounded-2xl bg-primary/10">
              <Users className="h-7 w-7 text-primary" />
            </div>
            <p className="mb-1 text-sm text-muted-foreground">{t("groups.empty")}</p>
            <Button variant="outline" size="sm" onClick={() => setCreateOpen(true)}>
              <Plus className="mr-2 h-4 w-4" />
              {t("groups.newGroup")}
            </Button>
          </div>
        </div>
      ) : (
        <div className="space-y-4">
          {groups.map((group) => {
            const draft = groupDrafts[group.id] || {
              name: group.name,
              memberIds: group.members || [],
              searchTerm: "",
            };
            const dirty =
              draft.name !== group.name || !equalIDs(draft.memberIds, group.members || []);
            const isSaving = savingGroupId === group.id;

            return (
              <Card key={group.id}>
                <CardContent className="space-y-4 pt-6">
                  <div className="flex items-start justify-between gap-4">
                    <div className="min-w-0 flex-1 space-y-2">
                      <Label htmlFor={`group-name-${group.id}`}>{t("common.name")}</Label>
                      <Input
                        id={`group-name-${group.id}`}
                        value={draft.name}
                        onChange={(e) =>
                          setGroupDrafts((prev) => ({
                            ...prev,
                            [group.id]: { ...draft, name: e.target.value },
                          }))
                        }
                        placeholder={t("groups.namePlaceholder")}
                      />
                      <p className="font-mono text-xs text-muted-foreground">{group.id}</p>
                    </div>
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-8 text-xs text-destructive hover:text-destructive"
                      onClick={() => setDeleteTarget(group)}
                    >
                      <Trash2 className="mr-1.5 h-3 w-3" />
                      {t("common.delete")}
                    </Button>
                  </div>

                  <div className="space-y-2">
                    <Label>{t("groups.members")}</Label>
                    <UserPicker
                      selectedIds={draft.memberIds}
                      selectedUsersById={knownUsersById}
                      searchTerm={draft.searchTerm}
                      searchResults={searchResultsByGroup[group.id] || []}
                      searchPlaceholder={t("groups.userSearchPlaceholder")}
                      selectedLabel={t("groups.selectedMembers")}
                      emptySelectedText={t("groups.noMembers")}
                      onSearchTermChange={(value) => {
                        setGroupDrafts((prev) => ({
                          ...prev,
                          [group.id]: { ...draft, searchTerm: value },
                        }));
                        if (!value.trim()) {
                          setSearchResultsByGroup((prev) => ({ ...prev, [group.id]: [] }));
                        }
                      }}
                      onAddUser={(user) => {
                        setKnownUsersById((prev) => ({ ...prev, [user.id]: user }));
                        setGroupDrafts((prev) => ({
                          ...prev,
                          [group.id]: {
                            ...draft,
                            memberIds: draft.memberIds.includes(user.id)
                              ? draft.memberIds
                              : [...draft.memberIds, user.id],
                          },
                        }));
                      }}
                      onRemoveUser={(userId) =>
                        setGroupDrafts((prev) => ({
                          ...prev,
                          [group.id]: {
                            ...draft,
                            memberIds: draft.memberIds.filter((id) => id !== userId),
                          },
                        }))
                      }
                      maxVisibleSelected={80}
                    />
                  </div>

                  <div className="flex justify-end">
                    <Button
                      variant="outline"
                      onClick={() => saveGroup(group.id)}
                      disabled={!draft.name.trim() || !dirty || isSaving}
                    >
                      {isSaving ? t("common.saving") : t("common.save")}
                    </Button>
                  </div>
                </CardContent>
              </Card>
            );
          })}
        </div>
      )}

      <Dialog
        open={createOpen}
        onOpenChange={(open) => {
          setCreateOpen(open);
          if (!open) resetCreateState();
        }}
      >
        <DialogContent className="max-h-[85vh] grid-rows-[auto_minmax(0,1fr)_auto]">
          <DialogHeader>
            <DialogTitle>{t("groups.newGroup")}</DialogTitle>
            <DialogDescription>{t("groups.createHint")}</DialogDescription>
          </DialogHeader>
          <div className="min-h-0 space-y-4 overflow-y-auto py-2 pr-1">
            <div className="space-y-2">
              <Label>{t("common.name")}</Label>
              <Input
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t("groups.namePlaceholder")}
              />
            </div>
            <div className="space-y-2">
              <Label>{t("groups.members")}</Label>
              <UserPicker
                selectedIds={newMemberIds}
                selectedUsersById={knownUsersById}
                searchTerm={createSearchTerm}
                searchResults={createSearchResults}
                searchPlaceholder={t("groups.userSearchPlaceholder")}
                selectedLabel={t("groups.selectedMembers")}
                emptySelectedText={t("groups.noMembers")}
                onSearchTermChange={setCreateSearchTerm}
                onAddUser={(user) => {
                  setKnownUsersById((prev) => ({ ...prev, [user.id]: user }));
                  setNewMemberIds((prev) => (prev.includes(user.id) ? prev : [...prev, user.id]));
                }}
                onRemoveUser={(userId) =>
                  setNewMemberIds((prev) => prev.filter((id) => id !== userId))
                }
                maxVisibleSelected={40}
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button onClick={handleCreate} disabled={!name.trim() || creating}>
              {creating ? t("common.creating") : t("common.create")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog open={!!deleteTarget} onOpenChange={() => setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("groups.deleteTitle")}</AlertDialogTitle>
            <AlertDialogDescription>{t("groups.deleteDescription")}</AlertDialogDescription>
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
