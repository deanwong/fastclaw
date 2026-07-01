"use client";

import { useEffect, useMemo, useState } from "react";
import {
  adminUpdateWorkspaceUserQuota,
  type WorkspaceQuotaUserRow,
  type WorkspaceUsageRank,
} from "@/api/workspace";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useLocale } from "@/i18n";
import { fmtBytes } from "./workspace-usage-cards";

const GIB = 1024 * 1024 * 1024;

type QuotaMode = "off" | "monitor" | "block";

type QuotaEditableRow = Pick<
  WorkspaceUsageRank,
  "key" | "hardLimitBytes" | "enforcementMode"
> &
  Partial<Pick<WorkspaceQuotaUserRow, "userId">>;

export function WorkspaceQuotaDialog({
  row,
  displayName,
  open,
  onOpenChange,
  onSaved,
}: {
  row: QuotaEditableRow | null;
  displayName: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: () => Promise<void> | void;
}) {
  const { t } = useLocale();
  const [hardGiB, setHardGiB] = useState("0");
  const [mode, setMode] = useState<QuotaMode>("off");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!row) return;
    setHardGiB(bytesToGiBInput(row.hardLimitBytes || 0));
    setMode(normalizeMode(row.enforcementMode));
    setError("");
  }, [row]);

  const preview = useMemo(() => {
    const hard = parseGiB(hardGiB);
    return hard === null ? "-" : fmtBytes(hard);
  }, [hardGiB]);

  async function save() {
    if (!row) return;
    const hard = parseGiB(hardGiB);
    if (hard === null) {
      setError(t("admin.workspaceUsage.quotaInvalid"));
      return;
    }
    setSaving(true);
    setError("");
    try {
      await adminUpdateWorkspaceUserQuota(row.key, {
        hardLimitBytes: hard,
        enforcementMode: mode,
        hasOverride: true,
      });
      await onSaved();
      onOpenChange(false);
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : t("admin.workspaceUsage.quotaSaveFailed"),
      );
    } finally {
      setSaving(false);
    }
  }

  async function clearOverride() {
    if (!row) return;
    setSaving(true);
    setError("");
    try {
      await adminUpdateWorkspaceUserQuota(row.key, {
        hardLimitBytes: 0,
        enforcementMode: "off",
        hasOverride: false,
      });
      await onSaved();
      onOpenChange(false);
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : t("admin.workspaceUsage.quotaSaveFailed"),
      );
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            {t("admin.workspaceUsage.quotaDialogTitle")}
          </DialogTitle>
          <DialogDescription>
            {displayName || row?.key || "-"}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="grid gap-2">
            <Label htmlFor="workspace-hard-limit">
              {t("admin.workspaceUsage.hardLimitGiB")}
            </Label>
            <Input
              id="workspace-hard-limit"
              inputMode="decimal"
              value={hardGiB}
              onChange={(e) => setHardGiB(e.target.value)}
            />
            <p className="text-xs text-muted-foreground">{preview}</p>
          </div>
          <div className="grid gap-2">
            <Label>{t("admin.workspaceUsage.enforcementMode")}</Label>
            <Select
              value={mode}
              onValueChange={(v) => v && setMode(normalizeMode(v))}
            >
              <SelectTrigger className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="off">
                  {t("admin.workspaceUsage.modeOff")}
                </SelectItem>
                <SelectItem value="monitor">
                  {t("admin.workspaceUsage.modeMonitor")}
                </SelectItem>
                <SelectItem value="block">
                  {t("admin.workspaceUsage.modeBlock")}
                </SelectItem>
              </SelectContent>
            </Select>
          </div>
          {error && <p className="text-sm text-destructive">{error}</p>}
        </div>
        <DialogFooter>
          <Button
            variant="ghost"
            onClick={() => void clearOverride()}
            disabled={saving || !row}
          >
            {t("admin.workspaceUsage.clearQuotaOverride")}
          </Button>
          <Button
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={saving}
          >
            {t("common.cancel")}
          </Button>
          <Button onClick={() => void save()} disabled={saving || !row}>
            {saving ? t("admin.workspaceUsage.savingQuota") : t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function normalizeMode(value?: string | null): QuotaMode {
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
