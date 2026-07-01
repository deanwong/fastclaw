"use client";

import { Pencil } from "lucide-react";
import type { WorkspaceQuotaUserRow } from "@/api/workspace";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useLocale } from "@/i18n";
import { fmtBytes, fmtCount, fmtTime } from "./workspace-usage-cards";

export function WorkspaceQuotaPolicyTable({
  items,
  onEdit,
}: {
  items: WorkspaceQuotaUserRow[];
  onEdit: (row: WorkspaceQuotaUserRow) => void;
}) {
  const { t } = useLocale();

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("admin.workspaceUsage.userCol")}</TableHead>
          <TableHead className="text-right">
            {t("admin.workspaceUsage.sizeCol")}
          </TableHead>
          <TableHead className="text-right">
            {t("admin.workspaceUsage.sessionsCol")}
          </TableHead>
          <TableHead className="text-right">
            {t("admin.workspaceUsage.quotaCol")}
          </TableHead>
          <TableHead className="text-right">
            {t("admin.workspaceUsage.scannedCol")}
          </TableHead>
          <TableHead className="text-right">
            {t("admin.workspaceUsage.actionsCol")}
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((row) => (
          <TableRow key={row.userId}>
            <TableCell className="max-w-[260px]">
              <div className="truncate font-medium">
                {row.displayName || row.username || row.userId}
              </div>
              <div className="truncate text-xs text-muted-foreground">
                {row.userId}
              </div>
            </TableCell>
            <TableCell className="text-right tabular-nums">
              {fmtBytes(row.hotSizeBytes)}
            </TableCell>
            <TableCell className="text-right tabular-nums">
              {fmtCount(row.sessionCount)}
            </TableCell>
            <TableCell className="text-right whitespace-nowrap">
              <div className="text-xs leading-5">
                <div>
                  {row.hardLimitBytes > 0
                    ? fmtBytes(row.hardLimitBytes)
                    : t("admin.workspaceUsage.unlimited")}
                </div>
                <div className="text-muted-foreground">
                  {row.enforcementMode || "off"} /{" "}
                  {row.quotaState || row.quotaStatus || "ok"}
                </div>
                <div className="text-muted-foreground">
                  {row.userHardLimitBytes && row.userHardLimitBytes > 0
                    ? t("admin.workspaceUsage.userOverride")
                    : t("admin.workspaceUsage.globalDefault")}
                </div>
              </div>
            </TableCell>
            <TableCell className="text-right whitespace-nowrap text-xs text-muted-foreground">
              {fmtTime(row.scannedAt)}
            </TableCell>
            <TableCell className="text-right">
              <Button
                variant="outline"
                size="icon-sm"
                onClick={() => onEdit(row)}
                title={t("admin.workspaceUsage.editQuota")}
              >
                <Pencil className="h-4 w-4" />
              </Button>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
