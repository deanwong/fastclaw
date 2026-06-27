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
  adminGetWorkspaceUsage,
  type WorkspaceUsageReport,
  type WorkspaceUsageRank,
  type WorkspaceSessionUsage,
} from "@/api/workspace";
import { adminListAgents, adminListUsers } from "@/api/user";
import { useLocale } from "@/i18n";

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
  if (Number.isNaN(d.getTime())) return "—";
  return d.toLocaleString();
}

export default function AdminWorkspaceUsagePage() {
  const { t } = useLocale();
  const [report, setReport] = useState<WorkspaceUsageReport | null>(null);
  const [userNames, setUserNames] = useState<Record<string, string>>({});
  const [agentNames, setAgentNames] = useState<Record<string, string>>({});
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
        // Non-fatal — the page still renders raw IDs if lookup fails.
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
      setError(e instanceof Error ? e.message : t("admin.workspaceUsage.loadFailed"));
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
          <RefreshCcw className={`h-4 w-4 mr-2 ${loading ? "animate-spin" : ""}`} />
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
          hint={totals ? `${fmtCount(totals.sessionCount)} ${t("admin.workspaceUsage.sessions")}` : undefined}
        />
        <SummaryCard label={t("admin.workspaceUsage.totalFiles")} value={fmtCount(totalFiles)} />
        <SummaryCard label={t("admin.workspaceUsage.totalDirs")} value={fmtCount(totalDirs)} />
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

function renderDisplayName(rawKey: string, names: Record<string, string>): string {
  if (rawKey === "") return "system";
  return names[rawKey] ?? rawKey;
}

function SummaryCard({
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
          {icon ? <HardDrive className="h-4 w-4 text-muted-foreground" /> : null}
        </div>
        <p className="text-2xl font-semibold mt-2 break-all">{value}</p>
        {hint && <p className="text-xs text-muted-foreground mt-1">{hint}</p>}
      </CardContent>
    </Card>
  );
}

function UsageRankCard({
  title,
  rows,
  resolve,
}: {
  title: string;
  rows: WorkspaceUsageRank[];
  resolve: (key: string) => string;
}) {
  const { t } = useLocale();
  return (
    <Card>
      <CardContent>
        <h3 className="text-sm font-medium mb-3">{title}</h3>
        {rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("admin.workspaceUsage.noUsage")}</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("admin.workspaceUsage.nameCol")}</TableHead>
                <TableHead className="text-right">{t("admin.workspaceUsage.sizeCol")}</TableHead>
                <TableHead className="text-right">{t("admin.workspaceUsage.sessionsCol")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={row.key}>
                  <TableCell className="font-medium truncate max-w-[220px]" title={row.key}>
                    {resolve(row.key) || t("common.system")}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{fmtBytes(row.hotSizeBytes)}</TableCell>
                  <TableCell className="text-right tabular-nums">{fmtCount(row.sessionCount)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

function UsageSessionCard({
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
        <h3 className="text-sm font-medium mb-3">{t("admin.workspaceUsage.topSessions")}</h3>
        {rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("admin.workspaceUsage.noUsage")}</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("admin.workspaceUsage.sessionCol")}</TableHead>
                <TableHead>{t("admin.workspaceUsage.userCol")}</TableHead>
                <TableHead>{t("admin.workspaceUsage.agentCol")}</TableHead>
                <TableHead className="text-right">{t("admin.workspaceUsage.sizeCol")}</TableHead>
                <TableHead className="text-right">{t("admin.workspaceUsage.filesCol")}</TableHead>
                <TableHead className="text-right">{t("admin.workspaceUsage.stateCol")}</TableHead>
                <TableHead className="text-right">{t("admin.workspaceUsage.scannedCol")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={`${row.agentId}:${row.sessionId}`}>
                  <TableCell className="font-medium truncate max-w-[220px]" title={row.sessionId}>
                    {row.sessionId}
                  </TableCell>
                  <TableCell className="truncate max-w-[180px]" title={row.userId}>
                    {resolveUser(row.userId) || t("common.system")}
                  </TableCell>
                  <TableCell className="truncate max-w-[180px]" title={row.agentId}>
                    {resolveAgent(row.agentId) || row.agentId}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{fmtBytes(row.hotSizeBytes)}</TableCell>
                  <TableCell className="text-right tabular-nums">{fmtCount(row.fileCount)}</TableCell>
                  <TableCell className="text-right">{row.quotaStatus}</TableCell>
                  <TableCell className="text-right whitespace-nowrap">{fmtTime(row.scannedAt)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}
