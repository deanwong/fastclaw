"use client";

import { useState } from "react";
import { CheckCircle2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { connectAgentWeCom } from "@/lib/api";
import { appPath } from "@/lib/base-path";
import { useLocale } from "@/i18n";

export function ConnectWeComDialog({
  open,
  onOpenChange,
  agentId,
  onConnected,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  agentId: string;
  onConnected: () => void;
}) {
  const { t } = useLocale();
  const [botId, setBotId] = useState("");
  const [secret, setSecret] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const [connectedBotId, setConnectedBotId] = useState("");

  const reset = () => {
    setBotId("");
    setSecret("");
    setSubmitting(false);
    setError("");
    setConnectedBotId("");
  };

  const close = () => {
    reset();
    onOpenChange(false);
  };

  const handleOpenChange = (nextOpen: boolean) => {
    if (!nextOpen) reset();
    onOpenChange(nextOpen);
  };

  const submit = async () => {
    const nextBotId = botId.trim();
    const nextSecret = secret.trim();
    if (!nextBotId || !nextSecret || !agentId) return;
    setSubmitting(true);
    setError("");
    const res = await connectAgentWeCom(agentId, nextBotId, nextSecret);
    setSubmitting(false);
    if (res.error || !res.ok) {
      setError(res.error || t("agent.channels.connectFailed"));
      return;
    }
    setConnectedBotId(res.botId || nextBotId);
    onConnected();
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img
              src={appPath("/channels/wechat.svg")}
              alt="WeCom"
              className="h-5 w-5 object-contain scale-150"
            />
            {t("agent.channels.wecomConnectTitle")}
          </DialogTitle>
          <DialogDescription>
            {t("agent.channels.wecomConnectDesc")}
          </DialogDescription>
        </DialogHeader>

        {connectedBotId ? (
          <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/5 p-4 space-y-2">
            <div className="flex items-center gap-2">
              <CheckCircle2 className="h-4 w-4 text-emerald-500" />
              <span className="text-sm font-medium">
                {t("agent.channels.connectedLabel")}
              </span>
            </div>
            <p className="text-sm">
              {t("agent.channels.wecomConnectedPrefix")}{" "}
              <span className="font-mono">{connectedBotId}</span>.
            </p>
          </div>
        ) : (
          <div className="space-y-3 py-2">
            <div className="space-y-1.5">
              <Label htmlFor="wecom-bot-id">
                {t("agent.channels.wecomBotId")}
              </Label>
              <Input
                id="wecom-bot-id"
                value={botId}
                onChange={(e) => setBotId(e.target.value)}
                placeholder="bot_..."
                className="font-mono text-sm"
                autoFocus
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="wecom-secret">
                {t("agent.channels.wecomSecret")}
              </Label>
              <Input
                id="wecom-secret"
                type="password"
                value={secret}
                onChange={(e) => setSecret(e.target.value)}
                placeholder="sec_..."
                className="font-mono text-sm"
              />
            </div>
            {error && <p className="text-xs text-destructive">{error}</p>}
          </div>
        )}

        <DialogFooter>
          {connectedBotId ? (
            <Button onClick={close}>
              {t("agent.channels.done")}
            </Button>
          ) : (
            <>
              <Button
                variant="outline"
                onClick={close}
                disabled={submitting}
              >
                {t("common.cancel")}
              </Button>
              <Button
                onClick={submit}
                disabled={submitting || !botId.trim() || !secret.trim()}
              >
                {submitting
                  ? t("agent.channels.connecting")
                  : t("agent.channels.connect")}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
