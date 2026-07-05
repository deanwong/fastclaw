"use client";

import { X } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import type { GroupOption } from "@/lib/api";

interface GroupPickerProps {
  groups: GroupOption[];
  selectedGroups: GroupOption[];
  selectedIds: string[];
  searchTerm: string;
  searchPlaceholder: string;
  selectedLabel: string;
  emptySelectedText: string;
  emptySearchText: string;
  onSearchTermChange: (value: string) => void;
  onAddGroup: (group: GroupOption) => void;
  onRemoveGroup: (groupId: string) => void;
  helpText?: string;
  className?: string;
}

export function GroupPicker({
  groups,
  selectedGroups,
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
  return (
    <div className={cn("space-y-3", className)}>
      <Input
        value={searchTerm}
        onChange={(e) => onSearchTermChange(e.target.value)}
        placeholder={searchPlaceholder}
      />

      {searchTerm.trim() ? (
        groups.length > 0 ? (
          <div className="rounded-md border border-border">
          {groups.map((group) => {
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
                  <span className="flex min-w-0 items-center gap-2">
                    <span className="truncate">{group.name}</span>
                    {group.scope === "system" && (
                      <Badge variant="outline" className="h-5 shrink-0 px-1.5 text-[10px]">
                        system
                      </Badge>
                    )}
                  </span>
                  
                </span>
                <span className="truncate text-xs text-muted-foreground">
                  {selected ? selectedLabel : `${group.memberCount}`}
                </span>
              </button>
            );
          })}
        </div>
      ) : (
        <p className="text-sm text-muted-foreground">{emptySearchText}</p>
        )
      ) : null}

      <div className="space-y-2">
        <p className="text-xs font-medium text-muted-foreground">
          {selectedLabel}
        </p>
        {selectedIds.length === 0 ? (
          <p className="text-sm text-muted-foreground">{emptySelectedText}</p>
        ) : (
          <div className="flex flex-wrap gap-2">
            {selectedIds.map((groupId) => {
              const group = selectedGroups.find((item) => item.id === groupId);
              return (
                <span
                  key={groupId}
                  className="inline-flex items-center gap-1.5 rounded-md border border-border bg-muted/40 px-2 py-1 text-xs"
                >
                  <span className="max-w-[220px] truncate">
                    {group?.name || groupId}
                  </span>
                  {group?.scope === "system" && (
                    <Badge variant="outline" className="h-4 shrink-0 px-1 text-[10px]">
                      system
                    </Badge>
                  )}
                  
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
