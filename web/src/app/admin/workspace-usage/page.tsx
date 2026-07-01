"use client";

import { useCallback, useEffect, useState } from "react";
import { RefreshCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  adminGetWorkspaceUsage,
  type WorkspaceUsageReport,
} from "@/api/workspace";
import { adminListAgents, adminListUsers } from "@/api/user";
import { useLocale } from "@/i18n";
import { WorkspaceQuotaDialog } from "./workspace-quota-dialog";
import { WorkspaceUsageOverview } from "./workspace-usage-overview";
import { WorkspaceQuotaPolicyCard } from "./workspace-quota-policy-card";

type EditableQuotaRow = {
  key: string;
  userId?: string;
  hardLimitBytes?: number;
  enforcementMode?: string;
};

export default function AdminWorkspaceUsagePage() {
  const { t } = useLocale();
  const [report, setReport] = useState<WorkspaceUsageReport | null>(null);
  const [userNames, setUserNames] = useState<Record<string, string>>({});
  const [agentNames, setAgentNames] = useState<Record<string, string>>({});
  const [editingUser, setEditingUser] = useState<EditableQuotaRow | null>(null);
  const [quotaReloadToken, setQuotaReloadToken] = useState(0);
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

      <Tabs defaultValue="overview">
        <TabsList>
          <TabsTrigger value="overview">
            {t("admin.workspaceUsage.overviewTab")}
          </TabsTrigger>
          <TabsTrigger value="quota">
            {t("admin.workspaceUsage.quotaPolicyTab")}
          </TabsTrigger>
        </TabsList>
        <TabsContent value="overview" className="space-y-6">
          <WorkspaceUsageOverview
            report={report}
            userNames={userNames}
            agentNames={agentNames}
          />
        </TabsContent>
        <TabsContent value="quota">
          <WorkspaceQuotaPolicyCard
            reloadToken={quotaReloadToken}
            onEdit={(row) =>
              setEditingUser({
                key: row.userId,
                userId: row.userId,
                hardLimitBytes: row.hardLimitBytes,
                enforcementMode: row.enforcementMode,
              })
            }
          />
        </TabsContent>
      </Tabs>

      <WorkspaceQuotaDialog
        row={editingUser}
        displayName={
          editingUser
            ? renderDisplayName(
                "userId" in editingUser && editingUser.userId
                  ? editingUser.userId
                  : editingUser.key,
                userNames,
              )
            : ""
        }
        open={!!editingUser}
        onOpenChange={(open) => {
          if (!open) setEditingUser(null);
        }}
        onSaved={async () => {
          setQuotaReloadToken((v) => v + 1);
          await load();
        }}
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
