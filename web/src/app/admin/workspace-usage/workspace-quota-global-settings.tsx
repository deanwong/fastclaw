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

      <div className="grid gap-4 rounded-lg border p-4 md:grid-cols-[minmax(0,1fr)_220px_auto]">
        <div className="grid gap-2 content-start">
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
        <div className="grid gap-2 content-start">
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
          <div aria-hidden className="invisible text-xs">
            placeholder
          </div>
        </div>
        <div className="grid gap-2 content-start">
          <div className="h-5" />
          <Button onClick={onSave} disabled={saving} className="md:min-w-20">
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
