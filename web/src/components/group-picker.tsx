"use client";

import { X } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import type { GroupDetail } from "@/lib/api";

interface GroupPickerProps {
  groups: GroupDetail[];
  selectedIds: string[];
  searchTerm: string;
  searchPlaceholder: string;
  selectedLabel: string;
  emptySelectedText: string;
  emptySearchText: string;
  onSearchTermChange: (value: string) => void;
  onAddGroup: (group: GroupDetail) => void;
  onRemoveGroup: (groupId: string) => void;
  helpText?: string;
  className?: string;
}

export function GroupPicker({
  groups,
  selectedIds,
  searchTerm,
  searchPlaceholder,
  selectedLabel,
  emptySelectedText,
  emptySearchText,
  onSearchTermChange,
  onAddGroup,
  onRemoveGroup,
  helpText,
  className,
}: GroupPickerProps) {
  const normalizedTerm = searchTerm.trim().toLowerCase();
  const filteredGroups = normalizedTerm
    ? groups.filter((group) => {
        const name = group.name.toLowerCase();
        const id = group.id.toLowerCase();
        return name.includes(normalizedTerm) || id.includes(normalizedTerm);
      })
    : groups;

  return (
    <div className={cn("space-y-3", className)}>
      <Input
        value={searchTerm}
        onChange={(e) => onSearchTermChange(e.target.value)}
        placeholder={searchPlaceholder}
      />

      {filteredGroups.length > 0 ? (
        <div className="rounded-md border border-border">
          {filteredGroups.map((group) => {
            const selected = selectedIds.includes(group.id);
            return (
              <button
                key={group.id}
                type="button"
                className="flex w-full items-start justify-between gap-3 px-3 py-2 text-left text-sm hover:bg-muted disabled:cursor-default disabled:opacity-60 disabled:hover:bg-transparent"
                disabled={selected}
                onClick={() => onAddGroup(group)}
              >
                <span className="min-w-0">
                  <span className="block truncate">{group.name}</span>
                  <span className="font-mono text-xs text-muted-foreground">
                    {group.id}
                  </span>
                </span>
                <span className="truncate text-xs text-muted-foreground">
                  {selected ? selectedLabel : `${group.members?.length || 0}`}
                </span>
              </button>
            );
          })}
        </div>
      ) : (
        <p className="text-sm text-muted-foreground">{emptySearchText}</p>
      )}

      <div className="space-y-2">
        <p className="text-xs font-medium text-muted-foreground">
          {selectedLabel}
        </p>
        {selectedIds.length === 0 ? (
          <p className="text-sm text-muted-foreground">{emptySelectedText}</p>
        ) : (
          <div className="flex flex-wrap gap-2">
            {selectedIds.map((groupId) => {
              const group = groups.find((item) => item.id === groupId);
              return (
                <span
                  key={groupId}
                  className="inline-flex items-center gap-1.5 rounded-md border border-border bg-muted/40 px-2 py-1 text-xs"
                >
                  <span className="max-w-[220px] truncate">
                    {group?.name || groupId}
                  </span>
                  <span className="font-mono text-muted-foreground">
                    {groupId}
                  </span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    className="size-4 rounded-sm"
                    onClick={() => onRemoveGroup(groupId)}
                    aria-label={`Remove ${groupId}`}
                  >
                    <X className="size-3" />
                  </Button>
                </span>
              );
            })}
          </div>
        )}
      </div>

      {helpText && <p className="text-xs text-muted-foreground">{helpText}</p>}
    </div>
  );
}
