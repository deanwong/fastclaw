"use client";

import { useCallback, useEffect, useState } from "react";
import { HardDrive, RefreshCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  getUserWorkspaceUsage,
  type UserWorkspaceUsageReport,
  type WorkspaceUsageRank,
  type WorkspaceSessionUsage,
} from "@/api/workspace";
import { getAgents, type AgentDetail } from "@/api/agent";
import { useLocale } from "@/i18n";
import { fileUrl } from "@/api/workspace";

function fmtBytes(n: number): string {
  if (!Number.isFinite(n)) return "—";
  const abs = Math.abs(n);
  if (abs < 1024) return `${n} B`;
  if (abs < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`;
  if (abs < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MiB`;
  return `${(n / 1024 / 1024 / 1024).toFixed(2)} GiB`;
}

function fmtCount(n: number): string {
  if (!Number.isFinite(n)) return "—";
  return n.toLocaleString();
}

function fmtTime(value?: string): string {
  if (!value) return "—";
  const d = new Date(value);
  if (d.getTime() === 0) return "—";
  return d.toLocaleString(undefined, {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
}

function QuotaStatusBadge({ status }: { status?: string }) {
  const { t } = useLocale();
  if (!status || status === "unlimited" || status === "ok") return null;
  if (status === "over") {
    return (
      <span className="ml-2 inline-flex items-center rounded-md bg-destructive/10 px-2 py-0.5 text-xs font-semibold text-destructive ring-1 ring-inset ring-destructive/20">
        {t("workspaceUsage.overQuota")}
      </span>
    );
  }
  return (
    <span className="ml-2 inline-flex items-center rounded-md bg-amber-500/10 px-2 py-0.5 text-xs font-semibold text-amber-600 ring-1 ring-inset ring-amber-500/20">
      {t("workspaceUsage.nearingQuota")}
    </span>
  );
}

export default function UserWorkspaceUsagePage() {
  const { t } = useLocale();
  const [data, setData] = useState<UserWorkspaceUsageReport | null>(null);
  const [agents, setAgents] = useState<Record<string, AgentDetail>>({});
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);

  const fetchAll = useCallback(async (bg = false) => {
    if (bg) setRefreshing(true);
    else setLoading(true);

    try {
      const [usageRes, agentRows] = await Promise.all([
        getUserWorkspaceUsage(100),
        getAgents().catch(() => []),
      ]);
      setData(usageRes);
      
      const agentMap: Record<string, AgentDetail> = {};
      for (const a of agentRows) agentMap[a.id] = a;
      setAgents(agentMap);
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    fetchAll();
  }, [fetchAll]);

  if (loading && !data) {
    return (
      <div className="flex flex-1 items-center justify-center pt-24 text-muted-foreground">
        {t("common.loading")}
      </div>
    );
  }

  const rank = data?.rank || { hotSizeBytes: 0, fileCount: 0, dirCount: 0, sessionCount: 0, softLimitBytes: 0, quotaStatus: "" };
  const sessions = data?.sessions || [];

  return (
    <div className="mx-auto max-w-6xl space-y-6 p-6">
      <div className="flex items-center justify-between">
        <div className="space-y-1">
          <h2 className="text-2xl font-semibold tracking-tight">
            {t("workspaceUsage.title")}
          </h2>
          <p className="text-sm text-muted-foreground">
            {t("workspaceUsage.subtitle")}
          </p>
        </div>
        <Button
          variant="outline"
          size="sm"
          onClick={() => fetchAll(true)}
          disabled={refreshing}
        >
          <RefreshCcw
            className={`mr-2 h-4 w-4 ${refreshing ? "animate-spin text-primary" : ""}`}
          />
          {t("common.refresh")}
        </Button>
      </div>

      <div className="grid gap-4 md:grid-cols-4">
        <Card>
          <CardContent className="p-6">
            <div className="flex items-center gap-2 text-sm font-medium text-muted-foreground mb-2">
              <HardDrive className="h-4 w-4" />
              {t("workspaceUsage.totalDiskUsage")}
            </div>
            <div className="text-2xl font-bold">
              {fmtBytes(rank.hotSizeBytes)}
              <QuotaStatusBadge status={rank.quotaStatus} />
            </div>
            {rank.softLimitBytes && rank.softLimitBytes > 0 && (
              <p className="text-xs text-muted-foreground mt-1">
                {t("workspaceUsage.limit")}: {fmtBytes(rank.softLimitBytes)}
              </p>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardContent className="p-6">
            <div className="text-sm font-medium text-muted-foreground mb-2">
              Files
            </div>
            <div className="text-2xl font-bold">
              {fmtCount(rank.fileCount)}
            </div>
          </CardContent>
        </Card>
        <Card>
          <CardContent className="p-6">
            <div className="text-sm font-medium text-muted-foreground mb-2">
              Directories
            </div>
            <div className="text-2xl font-bold">
              {fmtCount(rank.dirCount)}
            </div>
          </CardContent>
        </Card>
        <Card>
          <CardContent className="p-6">
            <div className="text-sm font-medium text-muted-foreground mb-2">
              Active Sessions
            </div>
            <div className="text-2xl font-bold">
              {fmtCount(rank.sessionCount)}
            </div>
          </CardContent>
        </Card>
      </div>

      <Card>
        <div className="p-4 border-b border-border">
          <h3 className="font-semibold">{t("workspaceUsage.mySessions")}</h3>
        </div>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("workspaceUsage.agent")}</TableHead>
              <TableHead>{t("workspaceUsage.sessionId")}</TableHead>
              <TableHead className="text-right">{t("workspaceUsage.size")}</TableHead>
              <TableHead className="text-right">{t("workspaceUsage.items")}</TableHead>
              <TableHead className="text-right">{t("workspaceUsage.lastActive")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {sessions.map((row) => {
              const a = agents[row.agentId];
              return (
                <TableRow key={row.sessionId}>
                  <TableCell>
                    <div className="font-medium text-sm">
                      {a ? (a.name || a.id) : row.agentId}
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
                    {fmtTime(row.lastSeenAt as any)}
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
      </Card>
    </div>
  );
}
