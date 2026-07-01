"use client";

import { useEffect, useState } from "react";
import { Search } from "lucide-react";
import {
  adminGetWorkspaceQuotaSettings,
  adminListWorkspaceQuotaUsers,
  adminUpdateWorkspaceQuotaSettings,
  type WorkspaceQuotaUserRow,
} from "@/api/workspace";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useLocale } from "@/i18n";
import { WorkspaceQuotaGlobalSettings } from "./workspace-quota-global-settings";
import { WorkspaceQuotaPolicyTable } from "./workspace-quota-policy-table";

const GIB = 1024 * 1024 * 1024;

export function WorkspaceQuotaPolicyCard({
  onEdit,
}: {
  onEdit: (row: WorkspaceQuotaUserRow) => void;
}) {
  const { t } = useLocale();
  const [items, setItems] = useState<WorkspaceQuotaUserRow[]>([]);
  const [query, setQuery] = useState("");
  const [appliedQuery, setAppliedQuery] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [globalHardGiB, setGlobalHardGiB] = useState("0");
  const [globalMode, setGlobalMode] = useState<"off" | "monitor" | "block">(
    "off",
  );
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [offset, setOffset] = useState(0);
  const [total, setTotal] = useState(0);
  const limit = 20;

  useEffect(() => {
    void load(appliedQuery, offset);
  }, [appliedQuery, offset]);

  async function load(nextQuery: string, nextOffset: number) {
    setLoading(true);
    try {
      const [settings, data] = await Promise.all([
        adminGetWorkspaceQuotaSettings(),
        adminListWorkspaceQuotaUsers({
          query: nextQuery,
          limit,
          offset: nextOffset,
        }),
      ]);
      setEnabled(settings.enabled);
      setGlobalHardGiB(bytesToGiBInput(settings.hardLimitBytes || 0));
      setGlobalMode(normalizeMode(settings.enforcementMode));
      setItems(data.items);
      setTotal(data.total);
    } finally {
      setLoading(false);
    }
  }

  async function toggleEnabled(next: boolean) {
    const hardLimitBytes = parseGiB(globalHardGiB);
    if (hardLimitBytes === null) return;
    setSaving(true);
    try {
      const settings = await adminUpdateWorkspaceQuotaSettings({
        enabled: next,
        hardLimitBytes,
        enforcementMode: globalMode,
      });
      setEnabled(settings.enabled);
      await load(appliedQuery, offset);
    } finally {
      setSaving(false);
    }
  }

  async function saveGlobalPolicy() {
    const hardLimitBytes = parseGiB(globalHardGiB);
    if (hardLimitBytes === null) return;
    setSaving(true);
    try {
      const settings = await adminUpdateWorkspaceQuotaSettings({
        enabled,
        hardLimitBytes,
        enforcementMode: globalMode,
      });
      setEnabled(settings.enabled);
      setGlobalHardGiB(bytesToGiBInput(settings.hardLimitBytes || 0));
      setGlobalMode(normalizeMode(settings.enforcementMode));
      await load(appliedQuery, offset);
    } finally {
      setSaving(false);
    }
  }

  const page = Math.floor(offset / limit) + 1;
  const totalPages = Math.max(1, Math.ceil(total / limit));

  return (
    <Card>
      <CardContent className="space-y-4">
        <WorkspaceQuotaGlobalSettings
          enabled={enabled}
          hardGiB={globalHardGiB}
          mode={globalMode}
          saving={saving}
          onEnabledChange={(checked) => void toggleEnabled(checked)}
          onHardGiBChange={setGlobalHardGiB}
          onModeChange={setGlobalMode}
          onSave={() => void saveGlobalPolicy()}
          preview={parseGiB(globalHardGiB)}
        />

        <div className="flex flex-col gap-3 sm:flex-row">
          <div className="relative flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t("admin.workspaceUsage.searchUsersPlaceholder")}
              className="pl-8"
            />
          </div>
          <Button
            variant="outline"
            onClick={() => {
              setOffset(0);
              setAppliedQuery(query.trim());
            }}
            disabled={loading}
          >
            {t("admin.workspaceUsage.searchUsers")}
          </Button>
        </div>

        {items.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            {t("admin.workspaceUsage.noQuotaUsers")}
          </p>
        ) : (
          <WorkspaceQuotaPolicyTable items={items} onEdit={onEdit} />
        )}

        <div className="flex items-center justify-between text-sm">
          <p className="text-muted-foreground">
            {t("admin.workspaceUsage.quotaUsersCount", { total })}
          </p>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() => setOffset(Math.max(0, offset - limit))}
              disabled={offset === 0 || loading}
            >
              {t("admin.workspaceUsage.previousPage")}
            </Button>
            <span className="text-muted-foreground">
              {page} / {totalPages}
            </span>
            <Button
              variant="outline"
              size="sm"
              onClick={() => setOffset(offset + limit)}
              disabled={offset + limit >= total || loading}
            >
              {t("admin.workspaceUsage.nextPage")}
            </Button>
          </div>
        </div>
      </CardContent>
    </Card>
  );
}

function normalizeMode(value?: string | null): "off" | "monitor" | "block" {
  return value === "monitor" || value === "block" ? value : "off";
}

function bytesToGiBInput(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0";
  const value = bytes / GIB;
  return Number.isInteger(value) ? String(value) : value.toFixed(2);
}

function parseGiB(value: string): number | null {
  const trimmed = value.trim();
  if (!trimmed) return null;
  const parsed = Number(trimmed);
  if (!Number.isFinite(parsed) || parsed < 0) return null;
  return Math.round(parsed * GIB);
}
