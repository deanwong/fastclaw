"use client";

import { useEffect, useState } from "react";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import type { ContextStatusState } from "@/lib/chat-session-store";
import { cn } from "@/lib/utils";

export interface ContextBarProps {
  status: ContextStatusState | null;
  /** Fires when the user clicks "Compact now" — the parent posts /compact. */
  onCompact?: () => void;
  /** Translation function from the parent's useLocale(). */
  t: (key: string, vars?: Record<string, string | number>) => string;
  className?: string;
}

// Number of discrete cells in the segmented meter.
const SEGMENTS = 12;

// segmentColor maps a cell's position along the meter to a soft
// green→amber→red hue, so the bar reads as a gradient without a single loud
// accent. Lightness/saturation are kept muted so it doesn't fight the chat
// for attention. index 0 = calm green, last = warm red.
function segmentColor(index: number): string {
  const hue = 135 - (135 * index) / (SEGMENTS - 1); // 135° green → 0° red
  return `hsl(${hue}, 52%, 55%)`;
}

// Solid readout color for the percentage label + popover, keyed off overall
// fill so the number matches the leading edge of the meter.
function readoutColor(pct: number): string {
  const clamped = Math.min(Math.max(pct, 0), 1);
  const hue = 135 - 135 * clamped;
  return `hsl(${hue}, 48%, 45%)`;
}

function formatTokens(n: number): string {
  if (n >= 1000) return `${(n / 1000).toFixed(n >= 10000 ? 0 : 1)}k`;
  return String(n);
}

// formatPercent renders the fill as an integer percent, but never collapses a
// live-but-small session to "0%": a few thousand tokens against a 1M window is
// ~0.3%, which Math.round would floor to 0 and read as "empty". Show "<1%" in
// that band so a small conversation is still visibly non-zero.
function formatPercent(rawPct: number): string {
  const pct = Math.max(rawPct, 0);
  if (pct > 0 && pct < 0.01) return "<1%";
  return `${Math.round(pct * 100)}%`;
}

// compactPercent is the tight variant for the narrow vertical trigger, where
// a trailing "%" won't fit — the popover shows the full "<1%"/"12%" label.
function compactPercent(rawPct: number): string {
  const pct = Math.max(rawPct, 0);
  if (pct > 0 && pct < 0.01) return "<1";
  return String(Math.round(pct * 100));
}

/**
 * ContextBar is a compact, vertical segmented meter that sits beside the
 * composer (to its right) and reads like a water level: cells fill bottom→top
 * and shade from a calm green to red as the context window fills. Clicking
 * opens a popover with exact numbers, a "Compact now" action, and — briefly
 * after an auto-compaction — a note. Seeded from the persisted budget on load
 * so it survives a refresh.
 */
export function ContextBar({ status, onCompact, t, className }: ContextBarProps) {
  const [compactedNote, setCompactedNote] = useState<string | null>(null);

  // Surface a transient "compacted N→M" note driven by the backend's
  // context_status(compacted=true) event, relayed as a window CustomEvent by
  // useChatStream.
  useEffect(() => {
    function onCompacted(e: Event) {
      const detail = (e as CustomEvent).detail as {
        before?: number;
        after?: number;
      };
      setCompactedNote(
        t("chat.contextMeter.compactedNote", {
          before: detail?.before ?? 0,
          after: detail?.after ?? 0,
        }),
      );
      const timer = setTimeout(() => setCompactedNote(null), 8000);
      return () => clearTimeout(timer);
    }
    window.addEventListener("fastclaw:context-compacted", onCompacted);
    return () =>
      window.removeEventListener("fastclaw:context-compacted", onCompacted);
  }, [t]);

  // Nothing to show until the first usage lands (or a reload seeds it).
  if (!status) return null;

  const rawPct = status.percent;
  const pct = Math.min(Math.max(rawPct, 0), 1);
  const pctLabel = formatPercent(rawPct);
  const compactLabel = compactPercent(rawPct);
  const readout = readoutColor(rawPct);
  // How many cells are lit. Guarantee at least one lit cell once there's any
  // usage so the meter never reads as fully empty mid-conversation.
  const filled = Math.min(
    SEGMENTS,
    Math.max(pct > 0 ? 1 : 0, Math.round(pct * SEGMENTS)),
  );

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        className={cn(
          "flex h-full w-6 shrink-0 flex-col items-center justify-between gap-1 rounded-full border border-border/50 bg-background/70 px-1 py-2 shadow-sm backdrop-blur-md transition-colors hover:bg-background/90",
          className,
        )}
        title={t("chat.contextMeter.title")}
        aria-label={t("chat.contextMeter.title")}
      >
        {/* col-reverse so the first lit cell sits at the bottom (water level
            rises upward). flex-1 cells share the fixed pill height evenly so
            the meter stays crisp regardless of SEGMENTS. */}
        <span
          className="flex w-full flex-1 flex-col-reverse items-stretch gap-[2px]"
          aria-hidden
        >
          {Array.from({ length: SEGMENTS }).map((_, i) => (
            <span
              key={i}
              className="w-full flex-1 rounded-[1px] transition-colors duration-300"
              style={
                i < filled
                  ? { backgroundColor: segmentColor(i) }
                  : { backgroundColor: "var(--muted-foreground)", opacity: 0.15 }
              }
            />
          ))}
        </span>
        <span
          className="text-[9px] font-medium tabular-nums leading-none"
          style={{ color: readout }}
        >
          {compactLabel}
        </span>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" side="right" className="w-64 p-3">
        <div className="mb-2 flex items-center justify-between">
          <span className="text-sm font-medium">
            {t("chat.contextMeter.title")}
          </span>
          <span className="text-sm tabular-nums" style={{ color: readout }}>
            {pctLabel}
          </span>
        </div>
        <div className="mb-2 flex items-center gap-[3px]">
          {Array.from({ length: SEGMENTS }).map((_, i) => (
            <span
              key={i}
              className="h-2 flex-1 rounded-[1px]"
              style={
                i < filled
                  ? { backgroundColor: segmentColor(i) }
                  : { backgroundColor: "var(--muted-foreground)", opacity: 0.15 }
              }
            />
          ))}
        </div>
        <div className="mb-2 text-xs text-muted-foreground tabular-nums">
          {t("chat.contextMeter.usage", {
            used: formatTokens(status.used),
            window: formatTokens(status.window),
          })}
        </div>
        {compactedNote && (
          <div className="mb-2 rounded-md bg-amber-500/10 px-2 py-1.5 text-xs text-amber-700 dark:text-amber-300">
            {compactedNote}
          </div>
        )}
        {onCompact && (
          <button
            type="button"
            onClick={onCompact}
            className="w-full rounded-md border border-border px-3 py-1.5 text-xs text-foreground transition-colors hover:bg-muted/60"
          >
            {t("chat.contextMeter.compactNow")}
          </button>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
