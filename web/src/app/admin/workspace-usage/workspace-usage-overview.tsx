"use client";

import type { WorkspaceUsageReport } from "@/api/workspace";
import { useLocale } from "@/i18n";
import {
  SummaryCard,
  UsageRankCard,
  fmtBytes,
  fmtCount,
  fmtTime,
} from "./workspace-usage-cards";
import { UsageSessionCard } from "./workspace-session-card";

export function WorkspaceUsageOverview({
  report,
  userNames,
  agentNames,
}: {
  report: WorkspaceUsageReport | null;
  userNames: Record<string, string>;
  agentNames: Record<string, string>;
}) {
  const { t } = useLocale();
  const totals = report?.totals;
  const totalBytes = totals?.hotSizeBytes ?? 0;
  const totalFiles = totals?.fileCount ?? 0;
  const totalDirs = totals?.dirCount ?? 0;

  return (
    <div className="space-y-6">
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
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

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <UsageRankCard
          title={t("admin.workspaceUsage.topUsers")}
          rows={report?.topUsers ?? []}
          resolve={(key) => renderDisplayName(key, userNames)}
          showQuota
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
