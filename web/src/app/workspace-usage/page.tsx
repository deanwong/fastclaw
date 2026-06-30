"use client";

import { useCallback, useEffect, useState } from "react";
import { HardDrive, RefreshCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  getUserWorkspaceUsage,
  type UserWorkspaceUsageReport,
} from "@/api/workspace";
import { getAgents, type AgentDetail } from "@/api/agent";
import { useLocale } from "@/i18n";
import { fmtBytes, fmtCount } from "./workspace-usage-format";
import { WorkspaceSessionTable } from "./workspace-session-table";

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

  const rank = data?.rank || {
    hotSizeBytes: 0,
    fileCount: 0,
    dirCount: 0,
    sessionCount: 0,
    quotaStatus: "",
  };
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
          </CardContent>
        </Card>
        <Card>
          <CardContent className="p-6">
            <div className="text-sm font-medium text-muted-foreground mb-2">
              Files
            </div>
            <div className="text-2xl font-bold">{fmtCount(rank.fileCount)}</div>
          </CardContent>
        </Card>
        <Card>
          <CardContent className="p-6">
            <div className="text-sm font-medium text-muted-foreground mb-2">
              Directories
            </div>
            <div className="text-2xl font-bold">{fmtCount(rank.dirCount)}</div>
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
        <WorkspaceSessionTable sessions={sessions} agents={agents} />
      </Card>
    </div>
  );
}
