"use client";

import { useCallback, useEffect, useState } from "react";
import { Pencil, RefreshCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  adminGetWorkspaceUsage,
  type WorkspaceUsageRank,
  type WorkspaceUsageReport,
} from "@/api/workspace";
import { adminListAgents, adminListUsers } from "@/api/user";
import { useLocale } from "@/i18n";
import { WorkspaceQuotaDialog } from "./workspace-quota-dialog";
import {
  SummaryCard,
  UsageRankCard,
  fmtBytes,
  fmtCount,
  fmtTime,
} from "./workspace-usage-cards";
import { UsageSessionCard } from "./workspace-session-card";

export default function AdminWorkspaceUsagePage() {
  const { t } = useLocale();
  const [report, setReport] = useState<WorkspaceUsageReport | null>(null);
  const [userNames, setUserNames] = useState<Record<string, string>>({});
  const [agentNames, setAgentNames] = useState<Record<string, string>>({});
  const [editingUser, setEditingUser] = useState<WorkspaceUsageRank | null>(
    null,
  );
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    let aborted = false;
    (async () => {
      try {
        const [users, agents] = await Promise.all([
          adminListUsers({ limit: 500 }),
          adminListAgents(),
        ]);
        if (aborted) return;
        const nextUserNames: Record<string, string> = {};
        for (const row of users.users ?? []) {
          nextUserNames[row.id] = row.displayName || row.username || row.id;
        }
        const nextAgentNames: Record<string, string> = {};
        for (const row of agents.agents ?? []) {
          nextAgentNames[row.id] = row.name || row.id;
        }
        setUserNames(nextUserNames);
        setAgentNames(nextAgentNames);
      } catch {
        // Non-fatal; raw IDs are still useful for operations.
      }
    })();
    return () => {
      aborted = true;
    };
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const data = await adminGetWorkspaceUsage("current", 20);
      setReport(data);
    } catch (e) {
      setError(
        e instanceof Error ? e.message : t("admin.workspaceUsage.loadFailed"),
      );
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void load();
  }, [load]);

  const totals = report?.totals;
  const totalBytes = totals?.hotSizeBytes ?? 0;
  const totalFiles = totals?.fileCount ?? 0;
  const totalDirs = totals?.dirCount ?? 0;

  return (
    <div className="p-6 space-y-6 max-w-6xl mx-auto">
      <div className="flex items-center justify-between gap-4">
        <div>
          <h2 className="text-2xl font-semibold tracking-tight">
            {t("admin.workspaceUsage.title")}
          </h2>
          <p className="text-sm text-muted-foreground mt-1">
            {t("admin.workspaceUsage.subtitle")}
          </p>
        </div>
        <Button
          variant="outline"
          size="sm"
          onClick={() => void load()}
          disabled={loading}
          title={t("admin.workspaceUsage.refreshTitle")}
        >
          <RefreshCcw
            className={`h-4 w-4 mr-2 ${loading ? "animate-spin" : ""}`}
          />
          {t("common.refresh")}
        </Button>
      </div>

      {error && (
        <Card className="border-destructive/40 bg-destructive/5">
          <CardContent>
            <p className="text-sm text-destructive">{error}</p>
          </CardContent>
        </Card>
      )}

      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4">
        <SummaryCard
          label={t("admin.workspaceUsage.totalBytes")}
          value={fmtBytes(totalBytes)}
          hint={
            totals
              ? `${fmtCount(totals.sessionCount)} ${t("admin.workspaceUsage.sessions")}`
              : undefined
          }
        />
        <SummaryCard
          label={t("admin.workspaceUsage.totalFiles")}
          value={fmtCount(totalFiles)}
        />
        <SummaryCard
          label={t("admin.workspaceUsage.totalDirs")}
          value={fmtCount(totalDirs)}
        />
        <SummaryCard
          label={t("admin.workspaceUsage.scannedAt")}
          value={fmtTime(totals?.scannedAt)}
          icon={false}
        />
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <UsageRankCard
          title={t("admin.workspaceUsage.topUsers")}
          rows={report?.topUsers ?? []}
          resolve={(key) => renderDisplayName(key, userNames)}
          showQuota
          actions={(row) => (
            <Button
              variant="outline"
              size="icon-sm"
              onClick={() => setEditingUser(row)}
              title={t("admin.workspaceUsage.editQuota")}
            >
              <Pencil className="h-4 w-4" />
            </Button>
          )}
        />
        <UsageRankCard
          title={t("admin.workspaceUsage.topAgents")}
          rows={report?.topAgents ?? []}
          resolve={(key) => renderDisplayName(key, agentNames)}
        />
      </div>

      <UsageSessionCard
        rows={report?.topSessions ?? []}
        resolveUser={(key) => renderDisplayName(key, userNames)}
        resolveAgent={(key) => renderDisplayName(key, agentNames)}
      />

      <WorkspaceQuotaDialog
        row={editingUser}
        displayName={
          editingUser ? renderDisplayName(editingUser.key, userNames) : ""
        }
        open={!!editingUser}
        onOpenChange={(open) => {
          if (!open) setEditingUser(null);
        }}
        onSaved={load}
      />
    </div>
  );
}

function renderDisplayName(
  rawKey: string,
  names: Record<string, string>,
): string {
  if (rawKey === "") return "system";
  return names[rawKey] ?? rawKey;
}
