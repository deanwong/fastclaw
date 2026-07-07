import type { ChatStreamEvent } from "@/lib/api";

export const CHAT_ADMISSION_MESSAGE_ID = "chat-admission-status";

type Translate = (key: string, vars?: Record<string, string | number>) => string;

type ChatLikeMessage = {
  id: string;
  role: "agent" | string;
  content: string;
  timestamp: number;
};

export function formatChatAdmissionStatus(data: ChatStreamEvent["data"], t: Translate): string {
  return t("chat.queueStatusNoEstimate");
}

export function upsertChatAdmissionMessage<T extends ChatLikeMessage>(messages: T[], content: string): T[] {
  const idx = messages.findIndex((msg) => msg.id === CHAT_ADMISSION_MESSAGE_ID);
  if (idx >= 0) {
    const updated = [...messages];
    updated[idx] = { ...updated[idx], content, timestamp: Date.now() };
    return updated;
  }
  return [
    ...messages,
    {
      id: CHAT_ADMISSION_MESSAGE_ID,
      role: "agent",
      content,
      timestamp: Date.now(),
    } as T,
  ];
}

export function removeChatAdmissionMessage<T extends ChatLikeMessage>(messages: T[]): T[] {
  return messages.filter((msg) => msg.id !== CHAT_ADMISSION_MESSAGE_ID);
}
