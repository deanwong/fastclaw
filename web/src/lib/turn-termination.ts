import type { ChatStreamEvent, ToolResultMetadata } from "@/lib/api";

export function terminationMetadataFromEventData(
  data?: ChatStreamEvent["data"],
): ToolResultMetadata | undefined {
  const reason = typeof data?.reason === "string" ? data.reason : undefined;
  const message = typeof data?.message === "string" ? data.message : undefined;
  if (!reason && !message) return undefined;
  const meta: ToolResultMetadata = {
    turnTerminated: true,
    terminationReason: reason,
    terminationMessage: message,
  };
  if (reason === "iteration_cap") {
    meta.iterationCapReached = true;
    if (typeof data?.maxIterations === "number") {
      meta.iterationCapValue = data.maxIterations;
    }
  }
  return meta;
}

export function terminationTitle(meta?: ToolResultMetadata): string {
  switch (meta?.terminationReason) {
    case "iteration_cap":
      return "Iteration limit reached";
    case "loop_detected":
      return "Loop detected";
    case "provider_missing":
      return "Provider not configured";
    case "llm_error":
      return "Model request failed";
    case "panic_recovered":
      return "Internal error recovered";
    case "subagent_timeout":
      return "Sub-agent timed out";
    case "context_timeout":
      return "Server timeout";
    default:
      return "Turn terminated";
  }
}

export function terminationDescription(meta?: ToolResultMetadata): string {
  if (!meta?.turnTerminated) return "";
  if (meta.iterationCapReached) {
    const budget = meta.iterationCapValue ?? "the configured";
    return `Agent hit the ${budget} tool-call budget before finishing. The answer above was synthesized from partial results — fields may be marked unknown / partial. Continue the conversation to push further.`;
  }
  return meta.terminationMessage || "The turn stopped before it could continue.";
}

export function terminationNoticeTone(meta?: ToolResultMetadata): string {
  switch (meta?.terminationReason) {
    case "iteration_cap":
    case "loop_detected":
      return "border-amber-500/40 bg-amber-500/10 text-amber-900 dark:text-amber-200";
    default:
      return "border-rose-500/40 bg-rose-500/10 text-rose-900 dark:text-rose-200";
  }
}