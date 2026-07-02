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
import { useLocale } from "@/i18n";
import { fmtBytes } from "./workspace-usage-cards";

export function WorkspaceQuotaGlobalSettings({
  hardGiB,
  mode,
  saving,
  onHardGiBChange,
  onModeChange,
  onSave,
  preview,
}: {
  hardGiB: string;
  mode: "off" | "monitor" | "block";
  saving: boolean;
  onHardGiBChange: (value: string) => void;
  onModeChange: (value: "off" | "monitor" | "block") => void;
  onSave: () => void;
  preview: number | null;
}) {
  const { t } = useLocale();

  return (
    <>
      <div>
        <h3 className="text-sm font-medium">
          {t("admin.workspaceUsage.quotaPolicyTitle")}
        </h3>
        <p className="mt-1 text-sm text-muted-foreground">
          {t("admin.workspaceUsage.quotaPolicySubtitle")}
        </p>
      </div>

      <div className="rounded-lg border p-4">
        <div className="grid gap-x-4 gap-y-2 md:grid-cols-[minmax(0,1fr)_220px_auto]">
          <Label htmlFor="workspace-global-hard-limit">
            {t("admin.workspaceUsage.hardLimitGiB")}
          </Label>
          <Label>{t("admin.workspaceUsage.enforcementMode")}</Label>
          <div className="hidden md:block" />

          <Input
            id="workspace-global-hard-limit"
            inputMode="decimal"
            value={hardGiB}
            onChange={(e) => onHardGiBChange(e.target.value)}
          />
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
          <div className="flex items-center md:self-start">
            <Button onClick={onSave} disabled={saving} className="min-w-20">
              {t("common.save")}
            </Button>
          </div>

          <p className="text-xs text-muted-foreground">
            {preview === null ? "-" : fmtBytes(preview)}
          </p>
          <div className="hidden md:block" />
          <div className="hidden md:block" />
        </div>
      </div>
    </>
  );
}

function modeValue(value: string): "off" | "monitor" | "block" {
  return value === "monitor" || value === "block" ? value : "off";
}
