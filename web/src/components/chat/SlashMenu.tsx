"use client";

import Link from "next/link";
import { Terminal, Puzzle, SlidersHorizontal } from "lucide-react";
import type { SkillInfo } from "@/lib/api";

export type SlashCommand = { name: string; description: string };
export const BUILTIN_COMMANDS: SlashCommand[] = [
  { name: "new", description: "Clear session history" },
  { name: "reset", description: "Clear session history" },
  { name: "retry", description: "Re-run last message" },
  { name: "undo", description: "Undo last turn" },
  { name: "compact", description: "Compress context window" },
  { name: "status", description: "Agent status & memory info" },
  { name: "usage", description: "Session token/turn stats" },
  { name: "insights", description: "Activity insights (last N days)" },
  { name: "personality", description: "List or switch personality" },
  { name: "model", description: "Show or switch LLM model" },
  { name: "goal", description: "Persistent multi-turn objective" },
  { name: "help", description: "Show command help" },
  { name: "version", description: "Show version" },
];
export type SlashItem =
  | ({ kind: "command" } & SlashCommand)
  | ({ kind: "skill" } & SkillInfo);

export function SlashMenu({
  items,
  activeIndex,
  onHover,
  onSelect,
  onManageSkills,
  manageHref = "/skillhub/",
}: {
  items: SlashItem[];
  activeIndex: number;
  onHover: (i: number) => void;
  onSelect: (s: SlashItem) => void;
  onManageSkills?: () => void;
  manageHref?: string;
}) {
  return (
    <div className="absolute bottom-full left-0 right-0 mb-2 rounded-xl border border-border bg-popover shadow-lg overflow-hidden z-20">
      <div className="max-h-[320px] overflow-y-auto py-1">
        {items.map((it, i) => {
          const isCmd = it.kind === "command";
          const Icon = isCmd ? Terminal : Puzzle;
          const badge = isCmd ? "command" : (it.type || "skill");
          const label = isCmd ? `/${it.name}` : it.name;
          return (
            <button
              key={`${it.kind}-${it.name}`}
              // onMouseDown fires before the textarea's onBlur so the click
              // isn't swallowed by the blur-driven menu close.
              onMouseDown={(e) => {
                e.preventDefault();
                onSelect(it);
              }}
              onMouseEnter={() => onHover(i)}
              className={`w-full flex items-start gap-3 px-3 py-2 text-left transition-colors ${
                i === activeIndex ? "bg-muted/60" : "hover:bg-muted/40"
              }`}
            >
              <Icon className="h-4 w-4 mt-0.5 shrink-0 text-muted-foreground" />
              <div className="flex-1 min-w-0">
                <div className="flex items-center gap-2">
                  <p className="text-sm font-medium truncate">{label}</p>
                  <span className="text-[10px] uppercase tracking-wider text-muted-foreground/70">
                    {badge}
                  </span>
                </div>
                {it.description && (
                  <p className="text-xs text-muted-foreground line-clamp-1">
                    {it.description}
                  </p>
                )}
              </div>
            </button>
          );
        })}
      </div>
      {onManageSkills ? (
        <button
          type="button"
          onMouseDown={(e) => {
            e.preventDefault();
            onManageSkills();
          }}
          className="flex w-full items-center gap-2 border-t border-border px-3 py-2 text-left text-xs text-muted-foreground transition-colors hover:bg-muted/30 hover:text-foreground"
        >
          <SlidersHorizontal className="h-3.5 w-3.5" />
          Manage Skills
        </button>
      ) : (
        <Link
          href={manageHref}
          className="flex items-center gap-2 border-t border-border px-3 py-2 text-xs text-muted-foreground hover:text-foreground hover:bg-muted/30 transition-colors"
        >
          <SlidersHorizontal className="h-3.5 w-3.5" />
          Manage Skills
        </Link>
      )}
    </div>
  );
}
