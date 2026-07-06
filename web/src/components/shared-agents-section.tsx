"use client";

import { useEffect, useState } from "react";
import { Bot, ChevronLeft, ChevronRight } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { apiURL, appPath } from "@/lib/base-path";
import type { AgentDetail, SharedAgentsPage } from "@/lib/api";

const PAGE_SIZE = 20;

function SharedAgentAvatar({ agent }: { agent: AgentDetail }) {
  const [failed, setFailed] = useState(false);
  if (!agent.avatarUrl || failed) {
    return (
      <div className="flex size-12 shrink-0 items-center justify-center rounded-full border border-primary/15 bg-primary/10 dark:bg-primary/15">
        <Bot className="size-6 text-primary" />
      </div>
    );
  }
  return (
    // eslint-disable-next-line @next/next/no-img-element
    <img
      src={apiURL(agent.avatarUrl)}
      alt={agent.name || agent.id}
      className="size-12 shrink-0 rounded-full object-cover"
      onError={() => setFailed(true)}
    />
  );
}

function ownerLabel(agent: AgentDetail) {
  return agent.ownerDisplayName || agent.ownerUsername || agent.userId || "";
}

export function SharedAgentsSection({
  title,
  description,
  emptyText,
  badge,
  load,
}: {
  title: string;
  description: string;
  emptyText: string;
  badge: string;
  load: (offset: number, limit: number) => Promise<SharedAgentsPage>;
}) {
  const [agents, setAgents] = useState<AgentDetail[]>([]);
  const [offset, setOffset] = useState(0);
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let aborted = false;
    load(offset, PAGE_SIZE)
      .then((page) => {
        if (aborted) return;
        setAgents(page.agents);
        setHasMore(page.hasMore);
      })
      .catch(() => {
        if (!aborted) {
          setAgents([]);
          setHasMore(false);
        }
      })
      .finally(() => {
        if (!aborted) setLoading(false);
      });
    return () => {
      aborted = true;
    };
  }, [load, offset]);

  return (
    <section className="space-y-3">
      <div className="flex items-center justify-between gap-4">
        <div className="min-w-0">
          <h3 className="text-base font-semibold tracking-tight">{title}</h3>
          <p className="text-sm text-muted-foreground">{description}</p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="icon-sm"
            disabled={offset === 0 || loading}
            onClick={() => {
              setLoading(true);
              setOffset((prev) => Math.max(0, prev - PAGE_SIZE));
            }}
            aria-label="Previous page"
          >
            <ChevronLeft className="size-4" />
          </Button>
          <Button
            type="button"
            variant="outline"
            size="icon-sm"
            disabled={!hasMore || loading}
            onClick={() => {
              setLoading(true);
              setOffset((prev) => prev + PAGE_SIZE);
            }}
            aria-label="Next page"
          >
            <ChevronRight className="size-4" />
          </Button>
        </div>
      </div>

      {loading ? (
        <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {[1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-44" />
          ))}
        </div>
      ) : agents.length === 0 ? (
        <div className="rounded-lg border border-border bg-card px-5 py-8 text-sm text-muted-foreground">
          {emptyText}
        </div>
      ) : (
        <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {agents.map((agent) => (
            <div
              key={agent.id}
              className="group flex h-full cursor-pointer flex-col rounded-lg border border-border bg-card p-5 transition-colors hover:bg-muted/50"
              onClick={() => {
                window.location.href = appPath(`/agents/${agent.id}/chat/`);
              }}
            >
              <div className="mb-4 flex items-start justify-between gap-3">
                <SharedAgentAvatar agent={agent} />
                <Badge variant="outline" className="shrink-0 bg-muted/40 text-muted-foreground">
                  {badge}
                </Badge>
              </div>
              <p className="mb-1 truncate text-base font-medium">{agent.name || agent.id}</p>
              <p className={`truncate font-mono text-xs text-muted-foreground ${agent.description ? "" : "mb-3"}`}>
                {agent.id}
              </p>
              {agent.description && (
                <p className="mb-3 mt-2 line-clamp-2 text-sm text-muted-foreground">
                  {agent.description}
                </p>
              )}
              <div className="mt-auto border-t border-border pt-3">
                <p className="truncate text-xs text-muted-foreground">
                  {ownerLabel(agent)}
                </p>
              </div>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
