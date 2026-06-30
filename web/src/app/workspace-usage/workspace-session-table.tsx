"use client";

import type { AgentDetail } from "@/api/agent";
import type { WorkspaceSessionUsage } from "@/api/workspace";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useLocale } from "@/i18n";
import { fmtBytes, fmtCount, fmtTime } from "./workspace-usage-format";

export function WorkspaceSessionTable({
  sessions,
  agents,
}: {
  sessions: WorkspaceSessionUsage[];
  agents: Record<string, AgentDetail>;
}) {
  const { t } = useLocale();

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("workspaceUsage.agent")}</TableHead>
          <TableHead>{t("workspaceUsage.sessionId")}</TableHead>
          <TableHead className="text-right">
            {t("workspaceUsage.size")}
          </TableHead>
          <TableHead className="text-right">
            {t("workspaceUsage.items")}
          </TableHead>
          <TableHead className="text-right">
            {t("workspaceUsage.lastActive")}
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {sessions.map((row) => {
          const a = agents[row.agentId];
          return (
            <TableRow key={row.sessionId}>
              <TableCell>
                <div className="font-medium text-sm">
                  {a ? a.name || a.id : row.agentId}
                </div>
              </TableCell>
              <TableCell>
                <div className="font-mono text-xs">{row.sessionId}</div>
                {row.projectId && (
                  <div className="text-[10px] text-muted-foreground">
                    {row.projectId}
                  </div>
                )}
              </TableCell>
              <TableCell className="text-right font-medium">
                {fmtBytes(row.hotSizeBytes)}
              </TableCell>
              <TableCell className="text-right text-muted-foreground">
                {fmtCount(row.fileCount)} {t("workspaceUsage.filesCount")}
              </TableCell>
              <TableCell className="text-right text-muted-foreground">
                {fmtTime(row.lastSeenAt)}
              </TableCell>
            </TableRow>
          );
        })}
        {sessions.length === 0 && (
          <TableRow>
            <TableCell
              colSpan={5}
              className="h-24 text-center text-muted-foreground"
            >
              {t("workspaceUsage.noSessionsFound")}
            </TableCell>
          </TableRow>
        )}
      </TableBody>
    </Table>
  );
}
