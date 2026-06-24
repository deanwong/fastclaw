"use client";

import { UnifiedSkillsPage } from "@/components/skills/UnifiedSkillsPage";
import { useAgentIdFromURL } from "@/hooks/use-agent-id";
import { useAgentName } from "@/hooks/use-agent-name";

export default function AgentSkillsPage() {
  const agentId = useAgentIdFromURL();
  const agentName = useAgentName(agentId);
  return <UnifiedSkillsPage context={{ kind: "agent", agentId, agentName }} />;
}
