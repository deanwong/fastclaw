"use client";

import { useState } from "react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { createAgentCronJob } from "@/api/plugin";
import { useLocale } from "@/i18n";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { PlusIcon } from "lucide-react";

export function CreateCronDialog({ onCreated }: { onCreated: () => void }) {
  const { t } = useLocale();
  const agentId = useAgentIdFromURL();
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [formData, setFormData] = useState({
    name: "",
    type: "cron",
    schedule: "",
    channel: "web",
    message: "",
    timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
  });

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!agentId) return;
    setLoading(true);
    setError(null);
    try {
      const res = await createAgentCronJob(agentId, formData);
      if (!res.ok) {
        throw new Error(res.error || "Failed to create job");
      }
      setOpen(false);
      onCreated();
      // Reset
      setFormData({
        name: "",
        type: "cron",
        schedule: "",
        channel: "web",
        message: "",
        timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
      });
    } catch (err: any) {
      setError(err.message);
    } finally {
      setLoading(false);
    }
  };

  const currentTypePlaceholder =
    formData.type === "cron"
      ? t("agent.scheduler.formScheduleCronPlaceholder") || "e.g. 0 * * * *"
      : formData.type === "interval"
        ? t("agent.scheduler.formScheduleIntervalPlaceholder") || "e.g. 5m, 2h"
        : t("agent.scheduler.formScheduleOncePlaceholder") || "e.g. 15:00";

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <Button size="sm" className="gap-1.5 h-8" onClick={() => setOpen(true)}>
        <PlusIcon className="w-4 h-4" />
        {t("common.create") || "Create"}
      </Button>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {t("agent.scheduler.createTitle") || "New Scheduled Task"}
          </DialogTitle>
          <DialogDescription>
            {t("agent.scheduler.createDesc") ||
              "Create a new recurring or one-time task for this agent."}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={handleSubmit} className="space-y-4 py-2">
          {error && <div className="text-destructive text-sm">{error}</div>}

          <div className="space-y-2">
            <Label>{t("agent.scheduler.formName") || "Task Name"}</Label>
            <Input
              value={formData.name}
              onChange={(e) =>
                setFormData({ ...formData, name: e.target.value })
              }
              placeholder={
                t("agent.scheduler.formNamePlaceholder") ||
                "e.g. Daily Standup Report"
              }
              required
            />
          </div>

          <div className="space-y-4">
            <div className="space-y-2">
              <Label>{t("agent.scheduler.formType") || "Type"}</Label>
              <Select
                value={formData.type}
                onValueChange={(v) => {
                  let defaultSched = "";
                  if (v === "interval") defaultSched = "5m";
                  setFormData({
                    ...formData,
                    type: v || "cron",
                    schedule: defaultSched,
                  });
                }}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="cron">
                    {t("agent.scheduler.formTypeCron") || "Cron Expression"}
                  </SelectItem>
                  <SelectItem value="interval">
                    {t("agent.scheduler.formTypeInterval") || "Interval"}
                  </SelectItem>
                  <SelectItem value="once">
                    {t("agent.scheduler.formTypeOnce") || "Once"}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-2">
              <Label>{t("agent.scheduler.formSchedule") || "Schedule"}</Label>
              {formData.type === "interval" ? (
                <div className="flex gap-2">
                  <Input
                    type="number"
                    min="1"
                    value={(() => {
                      const match = formData.schedule.match(/^(\d+)([mhd])$/);
                      return match ? match[1] : "";
                    })()}
                    onChange={(e) => {
                      const match = formData.schedule.match(/^(\d+)([mhd])$/);
                      const unit = match ? match[2] : "m";
                      setFormData({
                        ...formData,
                        schedule: `${e.target.value}${unit}`,
                      });
                    }}
                    placeholder="5"
                    required
                  />
                  <Select
                    value={(() => {
                      const match = formData.schedule.match(/^(\d+)([mhd])$/);
                      return match ? match[2] : "m";
                    })()}
                    onValueChange={(u) => {
                      const match = formData.schedule.match(/^(\d+)([mhd])$/);
                      const val = match ? match[1] : "5";
                      setFormData({ ...formData, schedule: `${val}${u}` });
                    }}
                  >
                    <SelectTrigger className="w-[120px]">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="m">
                        {t("agent.scheduler.unitMinutes") || "Minutes"}
                      </SelectItem>
                      <SelectItem value="h">
                        {t("agent.scheduler.unitHours") || "Hours"}
                      </SelectItem>
                      <SelectItem value="d">
                        {t("agent.scheduler.unitDays") || "Days"}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              ) : formData.type === "once" ? (
                <Input
                  type="datetime-local"
                  value={formData.schedule}
                  onChange={(e) =>
                    setFormData({ ...formData, schedule: e.target.value })
                  }
                  required
                />
              ) : (
                <Input
                  value={formData.schedule}
                  onChange={(e) =>
                    setFormData({ ...formData, schedule: e.target.value })
                  }
                  placeholder={currentTypePlaceholder}
                  required
                />
              )}
            </div>
          </div>

          <div className="space-y-2">
            <Label>
              {t("agent.scheduler.formMessage") || "Task Content (Prompt)"}
            </Label>
            <Textarea
              value={formData.message}
              onChange={(e) =>
                setFormData({ ...formData, message: e.target.value })
              }
              placeholder={
                t("agent.scheduler.formMessagePlaceholder") ||
                "e.g. Please summarize the data now..."
              }
              required
            />
            <p className="text-xs text-muted-foreground mt-1">
              {t("agent.scheduler.formMessageDesc") ||
                "The prompt to send to the agent when this task fires."}
            </p>
          </div>

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setOpen(false)}
              disabled={loading}
            >
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={loading}>
              {loading
                ? t("common.saving") || "Saving..."
                : t("common.save") || "Save"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
