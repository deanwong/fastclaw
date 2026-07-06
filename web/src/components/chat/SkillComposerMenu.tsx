"use client";

import Link from "next/link";
import React, { useLayoutEffect, useRef, useState } from "react";
import {
  Check,
  ChevronRight,
  FileUp,
  FolderPlus,
  Puzzle,
  Search,
  Settings2,
  X,
} from "lucide-react";
import type { SkillInfo } from "@/lib/api";
import { cn } from "@/lib/utils";
import { useLocale } from "@/i18n";

export type ComposerSkill = Pick<
  SkillInfo,
  "name" | "description" | "type" | "scope"
>;

export function buildSelectedSkillParams(skills: ComposerSkill[]) {
  return skills.map((skill) => ({
    name: skill.name,
    description: skill.description || undefined,
    type: skill.type || undefined,
    scope: skill.scope || undefined,
  }));
}

export function SkillComposerMenu({
  skills,
  selectedSkills,
  query,
  onQueryChange,
  onToggleSkill,
  onAttachFiles,
  onClose,
  disabled,
  manageHref,
  addHref,
  onManageSkills,
}: {
  skills: SkillInfo[];
  selectedSkills: ComposerSkill[];
  query: string;
  onQueryChange: (query: string) => void;
  onToggleSkill: (skill: SkillInfo) => void;
  onAttachFiles: () => void;
  onClose: () => void;
  disabled?: boolean;
  manageHref: string;
  addHref: string;
  onManageSkills?: () => void;
}) {
  const { t } = useLocale();
  // The menu pops up above the composer (bottom-full), so a long skill list
  // can overflow past the top of the viewport. Cap the scrollable list to the
  // room available above it (its bottom edge is anchored, so measuring it is
  // stable) and re-measure on resize.
  const listRef = useRef<HTMLDivElement>(null);
  const [listMaxHeight, setListMaxHeight] = useState(360);
  useLayoutEffect(() => {
    const measure = () => {
      const el = listRef.current;
      if (!el) return;
      const bottom = el.getBoundingClientRect().bottom;
      // Leave an 8px gap above the viewport top.
      const available = Math.max(96, bottom - 8);
      setListMaxHeight(Math.min(360, available));
    };
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, []);
  const selected = new Set(selectedSkills.map((skill) => skill.name));
  const q = query.trim().toLowerCase();
  const visibleSkills = skills
    .filter((skill) => {
      if (!q) return true;
      return (
        skill.name.toLowerCase().includes(q) ||
        (skill.description || "").toLowerCase().includes(q) ||
        (skill.type || "").toLowerCase().includes(q)
      );
    })
    .slice(0, 12);

  return (
    <div className="absolute bottom-full left-0 z-30 mb-2 flex max-w-[calc(100vw-2rem)] flex-col-reverse gap-1 sm:flex-row sm:items-end">
      <div className="w-[min(232px,calc(100vw-2rem))] overflow-hidden rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg">
        <MenuButton
          icon={<FileUp className="h-4 w-4" />}
          label={t("chat.skillComposer.addLocalFiles")}
          onClick={() => {
            onAttachFiles();
            onClose();
          }}
          disabled={disabled}
        />
        <MenuButton
          active
          icon={<Puzzle className="h-4 w-4" />}
          label={t("chat.skillComposer.useSkills")}
          trailing={<ChevronRight className="h-4 w-4 text-muted-foreground" />}
        />
      </div>

      <div className="w-[min(320px,calc(100vw-2rem))] overflow-hidden rounded-lg border border-border bg-popover text-popover-foreground shadow-lg sm:w-[320px]">
        <div className="flex items-center gap-2 border-b border-border px-3 py-2">
          <Search className="h-4 w-4 text-muted-foreground" />
          <input
            autoFocus
            value={query}
            onChange={(event) => onQueryChange(event.target.value)}
            placeholder={t("chat.skillComposer.searchSkills")}
            className="h-8 min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground/60"
          />
        </div>

        <div
          ref={listRef}
          className="overflow-y-auto p-1"
          style={{ maxHeight: listMaxHeight }}
        >
          {visibleSkills.length === 0 ? (
            <div className="px-3 py-8 text-center text-sm text-muted-foreground">
              {t("chat.skillComposer.noMatchingSkills")}
            </div>
          ) : (
            visibleSkills.map((skill) => {
              const checked = selected.has(skill.name);
              return (
                <button
                  key={skill.name}
                  type="button"
                  onClick={() => {
                    onToggleSkill(skill);
                    onClose();
                  }}
                  className={cn(
                    "flex w-full items-start gap-2 rounded-md px-3 py-2 text-left transition-colors hover:bg-muted/50",
                    checked && "bg-muted/70",
                  )}
                >
                  <Puzzle className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />
                  <div className="min-w-0 flex-1">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span className="truncate text-sm font-medium">
                        {skill.name}
                      </span>
                      <SkillBadge value={skill.scope || skill.type || t("chat.skillComposer.skillBadge")} />
                    </div>
                    <p className="line-clamp-1 text-xs text-muted-foreground">
                      {skill.description || t("common.noDescription")}
                    </p>
                  </div>
                  {checked && (
                    <Check className="mt-0.5 h-4 w-4 shrink-0 text-emerald-500" />
                  )}
                </button>
              );
            })
          )}
        </div>

        <div className="border-t border-border p-1">
          <Link
            href={addHref}
            className="flex items-center gap-2 rounded-md px-3 py-2 text-sm text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground"
            onClick={onClose}
          >
            <FolderPlus className="h-4 w-4" />
            {t("chat.skillComposer.addSkills")}
            <ChevronRight className="ml-auto h-4 w-4" />
          </Link>
          {onManageSkills ? (
            <button
              type="button"
              className="flex w-full items-center gap-2 rounded-md px-3 py-2 text-left text-sm text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground"
              onClick={() => {
                onClose();
                onManageSkills();
              }}
            >
              <Settings2 className="h-4 w-4" />
              {t("chat.skillComposer.manageSkills")}
            </button>
          ) : (
            <Link
              href={manageHref}
              className="flex items-center gap-2 rounded-md px-3 py-2 text-sm text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground"
              onClick={onClose}
            >
              <Settings2 className="h-4 w-4" />
              {t("chat.skillComposer.manageSkills")}
            </Link>
          )}
        </div>
      </div>
    </div>
  );
}

export function SelectedSkillChips({
  skills,
  onRemove,
}: {
  skills: ComposerSkill[];
  onRemove: (name: string) => void;
}) {
  const { t } = useLocale();
  if (skills.length === 0) return null;
  return (
    <div className="mb-2 flex flex-wrap gap-2 border-b border-border/60 pb-2">
      {skills.map((skill) => (
        <div
          key={skill.name}
          className="flex h-8 max-w-[220px] items-center gap-1.5 rounded-full border border-border bg-muted/45 pl-2.5 pr-1 text-xs"
          title={skill.description || skill.name}
        >
          <Puzzle className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
          <span className="truncate font-medium">{skill.name}</span>
          <button
            type="button"
            onClick={() => onRemove(skill.name)}
            className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-muted-foreground/15 hover:text-foreground"
            aria-label={t("chat.skillComposer.removeSkill", { name: skill.name })}
          >
            <X className="h-3 w-3" />
          </button>
        </div>
      ))}
    </div>
  );
}

function MenuButton({
  icon,
  label,
  trailing,
  active,
  disabled,
  onClick,
}: {
  icon: React.ReactNode;
  label: string;
  trailing?: React.ReactNode;
  active?: boolean;
  disabled?: boolean;
  onClick?: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      className={cn(
        "flex h-9 w-full items-center gap-2 rounded-md px-3 text-sm transition-colors",
        active ? "bg-muted/70 text-foreground" : "hover:bg-muted/45",
        disabled && "cursor-not-allowed opacity-45 hover:bg-transparent",
      )}
    >
      {icon}
      <span className="min-w-0 flex-1 truncate text-left">{label}</span>
      {trailing}
    </button>
  );
}

function SkillBadge({ value }: { value: string }) {
  return (
    <span className="shrink-0 rounded border border-border bg-background/60 px-1.5 py-0.5 text-[10px] leading-none text-muted-foreground">
      {value}
    </span>
  );
}
