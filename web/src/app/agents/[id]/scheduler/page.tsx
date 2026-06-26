"use client";

import { useCallback, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import {
  Clock,
  Trash2,
  Repeat,
  Calendar,
  Hourglass,
  MessageSquare,
} from "lucide-react";
import {
  listAgentCronJobs,
  deleteAgentCronJob,
  toggleAgentCronJob,
  type AgentCronJob,
} from "@/lib/api";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { useAgentName } from "@/hooks/use-agent-name";
import { useLocale } from "@/i18n";
import { CreateCronDialog } from "./cron-dialog";

// Scheduler page: lists every cron job the agent has on file. The
// `create_cron_job` tool the agent itself uses writes here, so anything
// you said in chat ("每分钟讲笑话", "5 分钟后提醒我睡觉") shows up as a
// row. Disable to pause without losing the job; delete to remove it.

function fmtSchedule(job: AgentCronJob): string {
  switch (job.type) {
    case "interval":
      return `every ${job.schedule}`;
    case "once":
      return `at ${job.schedule}`;
    case "cron":
    default:
      return job.schedule;
  }
}

function fmtRelative(iso?: string): string {
  if (!iso) return "—";
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return iso;
  const diff = t - Date.now();
  const abs = Math.abs(diff);
  const mins = Math.round(abs / 60_000);
  if (mins < 1) return diff > 0 ? "in <1m" : "just now";
  if (mins < 60) return diff > 0 ? `in ${mins}m` : `${mins}m ago`;
  const hours = Math.round(mins / 60);
  if (hours < 48) return diff > 0 ? `in ${hours}h` : `${hours}h ago`;
  const days = Math.round(hours / 24);
  return diff > 0 ? `in ${days}d` : `${days}d ago`;
}

// 新增：将 lastRun/nextRun 的 ISO 时间格式化为用户本地绝对时间，避免仅显示相对时间造成歧义。
function fmtAbsolute(iso?: string, timezone?: string): string {
  if (!iso) return "—";
  const t = new Date(iso);
  if (Number.isNaN(t.getTime())) return iso;
  return t.toLocaleString(undefined, {
    timeZone: timezone || undefined,
    timeZoneName: "short",
  });
}

function typeIcon(type: string) {
  switch (type) {
    case "interval":
      return <Repeat className="h-3.5 w-3.5" />;
    case "once":
      return <Hourglass className="h-3.5 w-3.5" />;
    case "cron":
    default:
      return <Calendar className="h-3.5 w-3.5" />;
  }
}

export default function AgentSchedulerPage() {
  const agentId = useAgentIdFromURL();
  const agentName = useAgentName(agentId);
  const { t } = useLocale();

  const [jobs, setJobs] = useState<AgentCronJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<AgentCronJob | null>(null);
  // Track in-flight toggles by job id so the row reflects optimistic
  // state and the switch doesn't double-fire while the request is open.
  const [toggling, setToggling] = useState<Record<string, boolean>>({});

  const refresh = useCallback(() => {
    if (!agentId) return;
    setLoading(true);
    listAgentCronJobs(agentId)
      .then((list) => {
        setJobs(list);
        setError("");
      })
      .catch((e) =>
        setError(e instanceof Error ? e.message : "Failed to load jobs"),
      )
      .finally(() => setLoading(false));
  }, [agentId]);

  useEffect(() => {
    refresh();
  }, [refresh]);

  const handleToggle = async (job: AgentCronJob, enabled: boolean) => {
    if (!agentId || toggling[job.id]) return;
    setToggling((m) => ({ ...m, [job.id]: true }));
    // Optimistic update — flip immediately, server is authoritative on
    // refresh. Reverts on failure.
    setJobs((prev) =>
      prev.map((j) => (j.id === job.id ? { ...j, enabled } : j)),
    );
    const res = await toggleAgentCronJob(agentId, job.id, enabled);
    setToggling((m) => {
      const { [job.id]: _drop, ...rest } = m;
      void _drop;
      return rest;
    });
    if (res.error || !res.ok) {
      setError(res.error || "Failed to update job");
      // Revert by refetching the canonical state.
      refresh();
    }
  };

  const handleDelete = async () => {
    if (!deleteTarget || !agentId) return;
    const target = deleteTarget;
    setDeleteTarget(null);
    const res = await deleteAgentCronJob(agentId, target.id);
    if (res.error) setError(res.error);
    refresh();
  };

  return (
    <div className="p-6 space-y-6 max-w-5xl mx-auto">
      <div className="flex items-center justify-between">
        <div>
          <div className="flex items-center gap-2">
            <Clock className="size-5 text-muted-foreground" />
            <h2 className="text-2xl font-semibold tracking-tight">
              {t("agent.scheduler.title")}
            </h2>
          </div>
          <p className="text-sm text-muted-foreground mt-1">
            {t("agent.scheduler.pageSubtitlePart1")}
            <strong>
              {agentName || t("agent.scheduler.thisAgent") || "this agent"}
            </strong>
            {t("agent.scheduler.pageSubtitlePart2")}
          </p>
          <p className="text-xs text-muted-foreground mt-2">
            {t("agent.scheduler.nlpHint")}
          </p>
        </div>
        <CreateCronDialog onCreated={refresh} />
      </div>

      {error && (
        <div className="rounded-lg border border-destructive/40 bg-destructive/5 p-4">
          <p className="text-sm text-destructive">{error}</p>
        </div>
      )}

      {loading ? (
        <div className="space-y-2">
          <Skeleton className="h-20" />
          <Skeleton className="h-20" />
          <Skeleton className="h-20" />
        </div>
      ) : jobs.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border bg-card/50 p-10 text-center">
          <Clock className="mx-auto size-8 text-muted-foreground/50 mb-3" />
          <p className="text-sm text-muted-foreground">
            {t("agent.scheduler.noJobs")}
          </p>
        </div>
      ) : (
        <div className="grid gap-3">
          {jobs.map((job) => (
            <JobRow
              key={job.id}
              job={job}
              busy={!!toggling[job.id]}
              onToggle={(enabled) => handleToggle(job, enabled)}
              onDelete={() => setDeleteTarget(job)}
            />
          ))}
        </div>
      )}

      <AlertDialog
        open={!!deleteTarget}
        onOpenChange={(v) => !v && setDeleteTarget(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("agent.scheduler.deleteTitle")}
            </AlertDialogTitle>
            <AlertDialogDescription>
              Remove <strong>{deleteTarget?.name || deleteTarget?.id}</strong>?
              This stops future runs and can&apos;t be undone. Existing chat
              history is preserved.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={handleDelete}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            >
              {t("common.delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

function JobRow({
  job,
  busy,
  onToggle,
  onDelete,
}: {
  job: AgentCronJob;
  busy: boolean;
  onToggle: (enabled: boolean) => void;
  onDelete: () => void;
}) {
  const { t } = useLocale();
  return (
    <div className="rounded-lg border border-border bg-card p-4">
      <div className="flex items-start justify-between gap-3">
        <div className="flex-1 min-w-0 space-y-2">
          <div className="flex items-center gap-2 flex-wrap">
            <span className="font-medium truncate">{job.name || job.id}</span>
            <Badge
              variant="outline"
              className="inline-flex items-center gap-1 text-[10px]"
            >
              {typeIcon(job.type)}
              {job.type}
            </Badge>
            <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">
              {fmtSchedule(job)}
            </code>
            {job.channel && (
              <span className="text-[11px] text-muted-foreground">
                {t("agent.scheduler.via")} {job.channel}
              </span>
            )}
            {/* 新增：在调度器列表展示任务关联的时区，帮助用户确认任务按哪个时区运行。 */}
            {job.timezone && (
              <span className="text-[11px] text-muted-foreground">
                {job.timezone}
              </span>
            )}
          </div>
          <div className="flex items-start gap-1.5 text-xs text-muted-foreground">
            <MessageSquare className="size-3.5 mt-0.5 shrink-0" />
            <span className="break-words">{job.message}</span>
          </div>
          <div className="flex flex-wrap gap-4 text-[11px] text-muted-foreground/80">
            <span>
              {t("agent.scheduler.lastRun")}{" "}
              <span className="font-mono">{fmtRelative(job.lastRun)}</span>
              {job.lastRun && (
                // 新增：在相对时间旁显示本地绝对时间，便于核对实际触发时刻。
                <span className="ml-1 text-muted-foreground/60">
                  ({fmtAbsolute(job.lastRun, job.timezone)})
                </span>
              )}
            </span>
            <span>
              {t("agent.scheduler.nextRun")}{" "}
              <span className="font-mono">{fmtRelative(job.nextRun)}</span>
              {job.nextRun && (
                // 新增：在相对时间旁显示本地绝对时间，便于核对实际触发时刻。
                <span className="ml-1 text-muted-foreground/60">
                  ({fmtAbsolute(job.nextRun, job.timezone)})
                </span>
              )}
            </span>
          </div>
        </div>
        <div className="flex items-center gap-1 shrink-0">
          <Switch
            checked={job.enabled}
            disabled={busy}
            onCheckedChange={(v) => onToggle(v)}
            aria-label={
              job.enabled ? t("common.disabled") : t("common.enabled")
            }
          />
          <Button
            size="icon"
            variant="ghost"
            className="text-destructive hover:text-destructive"
            onClick={onDelete}
          >
            <Trash2 className="size-4" />
          </Button>
        </div>
      </div>
    </div>
  );
}
