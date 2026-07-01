"use client";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useLocale } from "@/i18n";
import { fmtBytes } from "./workspace-usage-cards";

export function WorkspaceQuotaGlobalSettings({
  enabled,
  hardGiB,
  mode,
  saving,
  onEnabledChange,
  onHardGiBChange,
  onModeChange,
  onSave,
  preview,
}: {
  enabled: boolean;
  hardGiB: string;
  mode: "off" | "monitor" | "block";
  saving: boolean;
  onEnabledChange: (checked: boolean) => void;
  onHardGiBChange: (value: string) => void;
  onModeChange: (value: "off" | "monitor" | "block") => void;
  onSave: () => void;
  preview: number | null;
}) {
  const { t } = useLocale();

  return (
    <>
      <div className="flex flex-col gap-4 lg:flex-row lg:items-center lg:justify-between">
        <div>
          <h3 className="text-sm font-medium">
            {t("admin.workspaceUsage.quotaPolicyTitle")}
          </h3>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("admin.workspaceUsage.quotaPolicySubtitle")}
          </p>
        </div>
        <div className="flex items-center gap-3 rounded-lg border px-3 py-2">
          <div className="min-w-0">
            <div className="text-sm font-medium">
              {t("admin.workspaceUsage.globalQuotaSwitch")}
            </div>
            <div className="text-xs text-muted-foreground">
              {enabled
                ? t("admin.workspaceUsage.globalQuotaEnabled")
                : t("admin.workspaceUsage.globalQuotaDisabled")}
            </div>
          </div>
          <Switch
            checked={enabled}
            onCheckedChange={onEnabledChange}
            disabled={saving}
          />
        </div>
      </div>

      <div className="grid gap-4 rounded-lg border p-4 lg:grid-cols-[1fr_220px_auto]">
        <div className="grid gap-2">
          <Label htmlFor="workspace-global-hard-limit">
            {t("admin.workspaceUsage.hardLimitGiB")}
          </Label>
          <Input
            id="workspace-global-hard-limit"
            inputMode="decimal"
            value={hardGiB}
            onChange={(e) => onHardGiBChange(e.target.value)}
          />
          <p className="text-xs text-muted-foreground">
            {preview === null ? "-" : fmtBytes(preview)}
          </p>
        </div>
        <div className="grid gap-2">
          <Label>{t("admin.workspaceUsage.enforcementMode")}</Label>
          <Select
            value={mode}
            onValueChange={(v) => v && onModeChange(modeValue(v))}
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
        <div className="flex items-end">
          <Button onClick={onSave} disabled={saving}>
            {t("common.save")}
          </Button>
        </div>
      </div>
    </>
  );
}

function modeValue(value: string): "off" | "monitor" | "block" {
  return value === "monitor" || value === "block" ? value : "off";
}
