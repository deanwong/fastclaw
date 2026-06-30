"use client";

import type React from "react";
import { HardDrive } from "lucide-react";
import { Card, CardContent } from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import type { WorkspaceUsageRank } from "@/api/workspace";
import { useLocale } from "@/i18n";

export function fmtBytes(n: number): string {
  if (!Number.isFinite(n)) return "-";
  const abs = Math.abs(n);
  if (abs < 1024) return `${n} B`;
  if (abs < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`;
  if (abs < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MiB`;
  return `${(n / 1024 / 1024 / 1024).toFixed(2)} GiB`;
}

export function fmtCount(n: number): string {
  if (!Number.isFinite(n)) return "-";
  return n.toLocaleString();
}

export function fmtTime(value?: string): string {
  if (!value) return "-";
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return "-";
  return d.toLocaleString();
}

export function SummaryCard({
  label,
  value,
  hint,
  icon = true,
}: {
  label: string;
  value: string;
  hint?: string;
  icon?: boolean;
}) {
  return (
    <Card>
      <CardContent>
        <div className="flex items-center justify-between gap-3">
          <p className="text-sm text-muted-foreground">{label}</p>
          {icon ? (
            <HardDrive className="h-4 w-4 text-muted-foreground" />
          ) : null}
        </div>
        <p className="text-2xl font-semibold mt-2 break-all">{value}</p>
        {hint && <p className="text-xs text-muted-foreground mt-1">{hint}</p>}
      </CardContent>
    </Card>
  );
}

export function UsageRankCard({
  title,
  rows,
  resolve,
  actions,
  showQuota = false,
}: {
  title: string;
  rows: WorkspaceUsageRank[];
  resolve: (key: string) => string;
  actions?: (row: WorkspaceUsageRank) => React.ReactNode;
  showQuota?: boolean;
}) {
  const { t } = useLocale();
  return (
    <Card>
      <CardContent>
        <h3 className="text-sm font-medium mb-3">{title}</h3>
        {rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            {t("admin.workspaceUsage.noUsage")}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("admin.workspaceUsage.nameCol")}</TableHead>
                <TableHead className="text-right">
                  {t("admin.workspaceUsage.sizeCol")}
                </TableHead>
                <TableHead className="text-right">
                  {t("admin.workspaceUsage.sessionsCol")}
                </TableHead>
                {showQuota && (
                  <TableHead className="text-right">
                    {t("admin.workspaceUsage.quotaCol")}
                  </TableHead>
                )}
                {actions && (
                  <TableHead className="text-right">
                    {t("admin.workspaceUsage.actionsCol")}
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={row.key}>
                  <TableCell
                    className="font-medium truncate max-w-[220px]"
                    title={row.key}
                  >
                    <div className="truncate">
                      {resolve(row.key) || t("common.system")}
                    </div>
                    <div className="text-xs text-muted-foreground truncate">
                      {row.key}
                    </div>
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {fmtBytes(row.hotSizeBytes)}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {fmtCount(row.sessionCount)}
                  </TableCell>
                  {showQuota && (
                    <TableCell className="text-right whitespace-nowrap">
                      <QuotaSummary row={row} />
                    </TableCell>
                  )}
                  {actions && (
                    <TableCell className="text-right">{actions(row)}</TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

function QuotaSummary({ row }: { row: WorkspaceUsageRank }) {
  const { t } = useLocale();
  const hard =
    row.hardLimitBytes && row.hardLimitBytes > 0
      ? fmtBytes(row.hardLimitBytes)
      : t("admin.workspaceUsage.unlimited");
  return (
    <div className="text-xs leading-5">
      <div>{hard}</div>
      <div className="text-muted-foreground">
        {row.enforcementMode || "off"} /{" "}
        {row.quotaState || row.quotaStatus || "ok"}
      </div>
    </div>
  );
}
