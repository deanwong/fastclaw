import type { ChatStreamEvent, ToolResultMetadata } from "@/lib/api";

/** Minimal translation function shape — matches the `t` from `useLocale()`. */
type TFn = (key: string, vars?: Record<string, string | number>) => string;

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

export function terminationTitle(
  meta: ToolResultMetadata | undefined,
  t: TFn,
): string {
  switch (meta?.terminationReason) {
    case "iteration_cap":
      return t("chat.iterationLimit");
    case "loop_detected":
      return t("chat.termination.loopDetectedTitle");
    case "provider_missing":
      return t("chat.termination.providerMissingTitle");
    case "llm_error":
      return t("chat.termination.llmErrorTitle");
    case "panic_recovered":
      return t("chat.termination.panicRecoveredTitle");
    case "subagent_timeout":
      return t("chat.termination.subagentTimeoutTitle");
    case "context_timeout":
      return t("chat.termination.contextTimeoutTitle");
    default:
      return t("chat.termination.defaultTitle");
  }
}

export function terminationDescription(
  meta: ToolResultMetadata | undefined,
  t: TFn,
): string {
  if (!meta?.turnTerminated) return "";
  if (meta.iterationCapReached) {
    const budget = meta.iterationCapValue ?? "the configured";
    return t("chat.termination.iterationCapDesc", { budget });
  }
  // Show the raw provider error so users can see what actually failed
  // (rate limit, auth, unsupported feature, etc.). Truncate overly long
  // JSON error bodies to keep the notice readable.
  const msg = meta.terminationMessage;
  if (!msg) return t("chat.termination.noMessageDesc");
  return msg.length > 160 ? msg.slice(0, 160) + "…" : msg;
}

export function shouldShowTerminationNotice(
  meta: ToolResultMetadata | undefined,
): boolean {
  if (!meta?.turnTerminated) return false;
  if (meta.terminationReason === "terminal_tool_error") return false;
  return true;
}

export function terminationNoticeTone(meta?: ToolResultMetadata): string {
  switch (meta?.terminationReason) {
    case "iteration_cap":
    case "loop_detected":
      return "border-blue-500/40 bg-blue-500/10 text-blue-900 dark:text-blue-200";
    default:
      return "border-rose-500/40 bg-rose-500/10 text-rose-900 dark:text-rose-200";
  }
}
