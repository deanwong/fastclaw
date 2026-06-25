"use client";

import { X } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import type { UserSummary } from "@/lib/api";

interface UserPickerProps {
  selectedIds: string[];
  selectedUsersById?: Record<string, UserSummary>;
  searchTerm: string;
  searchResults: UserSummary[];
  searchPlaceholder: string;
  selectedLabel: string;
  emptySelectedText: string;
  onSearchTermChange: (value: string) => void;
  onAddUser: (user: UserSummary) => void;
  onRemoveUser: (userId: string) => void;
  helpText?: string;
  className?: string;
  maxVisibleSelected?: number;
}

function formatUserLabel(user: UserSummary | undefined, fallbackId?: string) {
  if (!user) return fallbackId || "";
  const username = user.username.trim();
  const displayName = user.displayName?.trim();
  if (displayName && username) {
    return `${displayName}(${username})`;
  }
  return displayName || username || fallbackId || "";
}

export function UserPicker({
  selectedIds,
  selectedUsersById = {},
  searchTerm,
  searchResults,
  searchPlaceholder,
  selectedLabel,
  emptySelectedText,
  onSearchTermChange,
  onAddUser,
  onRemoveUser,
  helpText,
  className,
  maxVisibleSelected = 80,
}: UserPickerProps) {
  const knownUsersById = {
    ...selectedUsersById,
    ...Object.fromEntries(searchResults.map((user) => [user.id, user])),
  };

  const visibleSelectedIds =
    selectedIds.length > maxVisibleSelected
      ? selectedIds.slice(0, maxVisibleSelected)
      : selectedIds;
  const hiddenSelectedCount = selectedIds.length - visibleSelectedIds.length;

  return (
    <div className={cn("space-y-3", className)}>
      <Input
        value={searchTerm}
        onChange={(e) => onSearchTermChange(e.target.value)}
        placeholder={searchPlaceholder}
      />

      {searchResults.length > 0 && (
        <div className="max-h-64 overflow-y-auto rounded-md border border-border">
          {searchResults.map((user) => {
            const selected = selectedIds.includes(user.id);
            return (
              <button
                key={user.id}
                type="button"
                className="flex w-full items-start justify-between gap-3 px-3 py-2 text-left text-sm hover:bg-muted disabled:cursor-default disabled:opacity-60 disabled:hover:bg-transparent"
                disabled={selected}
                onClick={() => onAddUser(user)}
              >
                <span className="min-w-0">
                  <span className="block truncate">{formatUserLabel(user)}</span>
                </span>
                <span className="truncate text-xs text-muted-foreground">
                  {selected ? selectedLabel : user.email}
                </span>
              </button>
            );
          })}
        </div>
      )}

      <div className="space-y-2">
        <p className="text-xs font-medium text-muted-foreground">
          {selectedLabel}
        </p>
        {selectedIds.length === 0 ? (
          <p className="text-sm text-muted-foreground">{emptySelectedText}</p>
        ) : (
          <div className="max-h-40 overflow-y-auto rounded-md border border-border bg-background p-2">
            <div className="flex flex-wrap gap-2">
              {visibleSelectedIds.map((userId) => {
                const user = knownUsersById[userId];
                return (
                  <span
                    key={userId}
                    className="inline-flex items-center gap-1.5 rounded-md border border-border bg-muted/40 px-2 py-1 text-xs"
                  >
                    <span className="max-w-[220px] truncate">
                      {formatUserLabel(user, userId)}
                    </span>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      className="size-4 rounded-sm"
                      onClick={() => onRemoveUser(userId)}
                      aria-label={`Remove ${userId}`}
                    >
                      <X className="size-3" />
                    </Button>
                  </span>
                );
              })}
              {hiddenSelectedCount > 0 && (
                <span className="inline-flex items-center rounded-md border border-dashed border-border px-2 py-1 text-xs text-muted-foreground">
                  +{hiddenSelectedCount} more
                </span>
              )}
            </div>
          </div>
        )}
      </div>

      {helpText && <p className="text-xs text-muted-foreground">{helpText}</p>}
    </div>
  );
}
