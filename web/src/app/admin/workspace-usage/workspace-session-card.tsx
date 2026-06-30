"use client";

import { Card, CardContent } from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import type { WorkspaceSessionUsage } from "@/api/workspace";
import { useLocale } from "@/i18n";
import { fmtBytes, fmtCount, fmtTime } from "./workspace-usage-cards";

export function UsageSessionCard({
  rows,
  resolveUser,
  resolveAgent,
}: {
  rows: WorkspaceSessionUsage[];
  resolveUser: (key: string) => string;
  resolveAgent: (key: string) => string;
}) {
  const { t } = useLocale();
  return (
    <Card>
      <CardContent>
        <h3 className="text-sm font-medium mb-3">
          {t("admin.workspaceUsage.topSessions")}
        </h3>
        {rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            {t("admin.workspaceUsage.noUsage")}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("admin.workspaceUsage.sessionCol")}</TableHead>
                <TableHead>{t("admin.workspaceUsage.userCol")}</TableHead>
                <TableHead>{t("admin.workspaceUsage.agentCol")}</TableHead>
                <TableHead className="text-right">
                  {t("admin.workspaceUsage.sizeCol")}
                </TableHead>
                <TableHead className="text-right">
                  {t("admin.workspaceUsage.filesCol")}
                </TableHead>
                <TableHead className="text-right">
                  {t("admin.workspaceUsage.stateCol")}
                </TableHead>
                <TableHead className="text-right">
                  {t("admin.workspaceUsage.scannedCol")}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={`${row.agentId}:${row.sessionId}`}>
                  <TableCell
                    className="font-medium truncate max-w-[220px]"
                    title={row.sessionId}
                  >
                    {row.sessionId}
                  </TableCell>
                  <TableCell
                    className="truncate max-w-[180px]"
                    title={row.userId}
                  >
                    {resolveUser(row.userId) || t("common.system")}
                  </TableCell>
                  <TableCell
                    className="truncate max-w-[180px]"
                    title={row.agentId}
                  >
                    {resolveAgent(row.agentId) || row.agentId}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {fmtBytes(row.hotSizeBytes)}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {fmtCount(row.fileCount)}
                  </TableCell>
                  <TableCell className="text-right">
                    {row.quotaStatus}
                  </TableCell>
                  <TableCell className="text-right whitespace-nowrap">
                    {fmtTime(row.scannedAt)}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}
