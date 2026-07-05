"use client";

import { useCallback, useEffect, useState } from "react";
import { AlertCircle, ChevronRight, Loader2, Package, Puzzle, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import {
  getAgentSkillPacks,
  getSkillPackSkills,
  setAgentSkillPacks,
  type SkillInfo,
  type SkillPackInfo,
} from "@/lib/api";
import { useLocale } from "@/i18n";
import { cn } from "@/lib/utils";

// AgentSkillPackTab lets an agent owner choose which skill packs the
// agent loads. Selection order is precedence: a later-selected pack
// overrides an earlier one on same-name skills, and the agent's own
// skills always win. The reserved "global" pack sorts first (backend).
export function AgentSkillPackTab({ agentId }: { agentId: string }) {
  const { t } = useLocale();
  const [available, setAvailable] = useState<SkillPackInfo[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [savingId, setSavingId] = useState<string | null>(null);

  const refresh = useCallback(() => {
    setLoading(true);
    setError(null);
    return getAgentSkillPacks(agentId)
      .then((resp) => {
        if (!resp.ok) {
          setError(resp.error || t("skillPacks.loadFailed"));
          return;
        }
        setAvailable(resp.available || []);
        setSelected(resp.selected || []);
      })
      .catch((err) =>
        setError(err instanceof Error ? err.message : t("skillPacks.loadFailed")),
      )
      .finally(() => setLoading(false));
  }, [agentId, t]);

  useEffect(() => {
    refresh();
  }, [refresh]);

  const isSelected = useCallback(
    (id: string) => selected.includes(id),
    [selected],
  );

  // The reserved "global" pack always loads and can't be toggled — the
  // backend loads it as a base layer regardless of selection. Split it out
  // so it renders as a locked, always-on row; only extra packs are
  // selectable. `selected` from the API never contains global.
  const reservedPacks = available.filter((p) => p.reserved);
  const extraPacks = available.filter((p) => !p.reserved);

  const toggle = async (id: string, next: boolean) => {
    // Enabling appends to the end so selection order = precedence.
    // Disabling removes the id while preserving the rest of the order.
    const nextSelected = next
      ? [...selected.filter((p) => p !== id), id]
      : selected.filter((p) => p !== id);
    const prev = selected;
    setSelected(nextSelected);
    setSavingId(id);
    setError(null);
    try {
      const resp = await setAgentSkillPacks(agentId, nextSelected);
      if (!resp.ok) {
        setSelected(prev);
        setError(resp.error || t("skillPacks.saveFailed"));
        return;
      }
      if (resp.selected) setSelected(resp.selected);
    } catch (err) {
      setSelected(prev);
      setError(err instanceof Error ? err.message : t("skillPacks.saveFailed"));
    } finally {
      setSavingId(null);
    }
  };

  // Dangling refs: pack ids the agent selected that no longer exist in
  // the catalog (pack was deleted after selection). The loader already
  // skips missing dirs harmlessly; surface them so the owner can clean up.
  const availableIds = new Set(available.map((p) => p.id));
  const danglingIds = selected.filter((id) => !availableIds.has(id));

  if (loading) {
    return (
      <div className="flex min-h-64 flex-col items-center justify-center rounded-lg border border-border bg-card px-6 text-center text-muted-foreground">
        <Loader2 className="h-8 w-8 animate-spin" />
        <p className="mt-3 text-sm font-medium">{t("skillPacks.loading")}</p>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="rounded-lg border border-border bg-muted/20 px-3 py-2 text-xs text-muted-foreground">
        {t("skillPacks.agentHelp")}
      </div>

      {error && (
        <div className="flex items-center gap-2 rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          <AlertCircle className="h-4 w-4 shrink-0" />
          {error}
        </div>
      )}

      {available.length === 0 ? (
        <div className="flex min-h-64 flex-col items-center justify-center rounded-lg border border-border bg-card px-6 text-center text-muted-foreground">
          <Package className="h-8 w-8" />
          <p className="mt-3 text-sm font-medium">{t("skillPacks.noPacks")}</p>
        </div>
      ) : (
        <div className="flex flex-col gap-2">
          {reservedPacks.map((pack) => (
            <PackRow
              key={pack.id}
              pack={pack}
              checked
              locked
              saving={false}
              onToggle={() => undefined}
            />
          ))}
          {extraPacks.map((pack) => (
            <PackRow
              key={pack.id}
              pack={pack}
              checked={isSelected(pack.id)}
              saving={savingId === pack.id}
              onToggle={(next) => toggle(pack.id, next)}
            />
          ))}
        </div>
      )}

      {danglingIds.length > 0 && (
        <div className="flex flex-col gap-2">
          {danglingIds.map((id) => (
            <div
              key={id}
              className="flex items-center justify-between gap-3 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3"
            >
              <div className="flex min-w-0 items-center gap-3">
                <AlertCircle className="h-5 w-5 shrink-0 text-amber-600 dark:text-amber-400" />
                <div className="min-w-0">
                  <span className="truncate text-sm font-medium">{id}</span>
                  <p className="text-xs text-amber-700 dark:text-amber-300">
                    {t("skillPacks.deletedPack")}
                  </p>
                </div>
              </div>
              <Button
                variant="ghost"
                size="sm"
                className="shrink-0 text-amber-700 hover:text-amber-900 dark:text-amber-300"
                onClick={() => toggle(id, false)}
                disabled={savingId === id}
              >
                {savingId === id ? (
                  <Loader2 className="mr-2 h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Trash2 className="mr-2 h-3.5 w-3.5" />
                )}
                {t("skillPacks.removeDangling")}
              </Button>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function PackRow({
  pack,
  checked,
  saving,
  locked = false,
  onToggle,
}: {
  pack: SkillPackInfo;
  checked: boolean;
  saving: boolean;
  // locked renders the row's switch as an always-on, disabled control —
  // used for the reserved "global" pack, which always loads and can't be
  // deselected.
  locked?: boolean;
  onToggle: (next: boolean) => void;
}) {
  const { t } = useLocale();
  const [expanded, setExpanded] = useState(false);
  const [skills, setSkills] = useState<SkillInfo[] | null>(null);
  const [loadingSkills, setLoadingSkills] = useState(false);
  const [skillsError, setSkillsError] = useState<string | null>(null);

  const toggleExpand = () => {
    const next = !expanded;
    setExpanded(next);
    if (next && skills === null && !loadingSkills) {
      setLoadingSkills(true);
      setSkillsError(null);
      getSkillPackSkills(pack.id)
        .then((list) => setSkills(list))
        .catch((err) => {
          setSkills([]);
          setSkillsError(
            err instanceof Error ? err.message : t("skillPacks.loadSkillsFailed"),
          );
        })
        .finally(() => setLoadingSkills(false));
    }
  };

  return (
    <div className="rounded-lg border border-border bg-card">
      <div className="flex items-center gap-3 p-3">
        <button
          type="button"
          onClick={toggleExpand}
          className="flex min-w-0 flex-1 items-center gap-3 text-left"
          title={t("skillPacks.previewSkills")}
        >
          <ChevronRight
            className={cn(
              "h-4 w-4 shrink-0 text-muted-foreground transition-transform",
              expanded && "rotate-90",
            )}
          />
          <Package className="h-5 w-5 shrink-0 text-primary" />
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <span className="truncate text-sm font-semibold">
                {pack.title || pack.id}
              </span>
              {pack.reserved && (
                <Badge variant="outline" className="text-[10px] text-muted-foreground">
                  {t("skillPacks.reserved")}
                </Badge>
              )}
              {locked && (
                <Badge variant="secondary" className="text-[10px]">
                  {t("skillPacks.alwaysLoaded")}
                </Badge>
              )}
              <Badge variant="outline" className="text-[10px] text-muted-foreground">
                {t("skillPacks.skillCount", { count: pack.skillCount })}
              </Badge>
            </div>
            {pack.description && (
              <p className="mt-0.5 truncate text-xs text-muted-foreground">
                {pack.description}
              </p>
            )}
          </div>
        </button>
        <div className="flex shrink-0 items-center gap-2">
          {saving && <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" />}
          <Switch
            checked={checked}
            onCheckedChange={(next) => onToggle(next)}
            disabled={saving || locked}
          />
        </div>
      </div>

      {expanded && (
        <div className="border-t border-border px-3 py-2.5">
          {loadingSkills ? (
            <div className="inline-flex items-center gap-2 text-xs text-muted-foreground">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              {t("skillPacks.loadingSkills")}
            </div>
          ) : skillsError ? (
            <p className="text-xs text-destructive">{skillsError}</p>
          ) : skills && skills.length > 0 ? (
            <div className="flex flex-wrap gap-1.5">
              {skills.map((skill) => (
                <span
                  key={skill.name}
                  className="inline-flex items-center gap-1 rounded-md border border-border bg-muted/30 px-2 py-0.5 text-[11px] text-muted-foreground"
                  title={skill.description}
                >
                  <Puzzle className="h-3 w-3" />
                  {skill.name}
                </span>
              ))}
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">{t("skillPacks.emptyPack")}</p>
          )}
        </div>
      )}
    </div>
  );
}
