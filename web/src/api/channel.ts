/**
 * api/channel.ts — Per-agent IM channel connections (Telegram, Discord,
 * Slack, WeChat, LINE, Feishu) and disconnection.
 */
import { apiFetch } from "./core";

export interface AgentChannel {
  type: string;
  accountId: string;
  botUsername?: string;
  botToken: string; // server-masked
  enabled: boolean;
  updatedAt?: string;
}

export async function getChannels() {
  const res = await apiFetch("/api/channels");
  return res.json();
}

export async function listAgentChannels(
  agentId: string,
): Promise<AgentChannel[]> {
  const res = await apiFetch(`/api/agents/${agentId}/channels`);
  if (!res.ok) return [];
  const data = await res.json();
  return data.channels || [];
}

export async function connectAgentTelegram(
  agentId: string,
  botToken: string,
): Promise<{ ok: boolean; botUsername?: string; error?: string }> {
  const res = await apiFetch(`/api/agents/${agentId}/channels/telegram`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ botToken }),
  });
  return res.json();
}

export async function connectAgentDiscord(
  agentId: string,
  botToken: string,
): Promise<{
  ok: boolean;
  botUsername?: string;
  botUserId?: string;
  error?: string;
}> {
  const res = await apiFetch(`/api/agents/${agentId}/channels/discord`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ botToken }),
  });
  return res.json();
}

export async function connectAgentSlack(
  agentId: string,
  botToken: string,
  appToken: string,
): Promise<{
  ok: boolean;
  teamName?: string;
  teamId?: string;
  botUserId?: string;
  error?: string;
}> {
  const res = await apiFetch(`/api/agents/${agentId}/channels/slack`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ botToken, appToken }),
  });
  return res.json();
}

export async function startAgentWeChatLogin(agentId: string): Promise<{
  sessionId?: string;
  qrCode?: string;
  qrCodeImg?: string;
  error?: string;
}> {
  const res = await apiFetch(
    `/api/agents/${agentId}/channels/wechat/login`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({}),
    },
  );
  return res.json();
}

export async function pollAgentWeChatLoginStatus(
  agentId: string,
  sessionId: string,
): Promise<{
  status?: "wait" | "scaned" | "confirmed" | "expired";
  connected?: boolean;
  accountId?: string;
  error?: string;
}> {
  const res = await apiFetch(
    `/api/agents/${agentId}/channels/wechat/login/status?session=${encodeURIComponent(sessionId)}`,
  );
  return res.json();
}

export async function connectAgentLINE(
  agentId: string,
  channelToken: string,
  channelSecret: string,
): Promise<{
  ok: boolean;
  botUserId?: string;
  botName?: string;
  basicId?: string;
  webhookUrl?: string;
  error?: string;
}> {
  const res = await apiFetch(`/api/agents/${agentId}/channels/line`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ channelToken, channelSecret }),
  });
  return res.json();
}

export async function connectAgentFeishu(
  agentId: string,
  appId: string,
  appSecret: string,
  verificationToken: string,
  encryptKey: string,
  useLongConn: boolean,
): Promise<{
  ok: boolean;
  appId?: string;
  botName?: string;
  botOpenId?: string;
  webhookUrl?: string;
  useLongConn?: boolean;
  error?: string;
}> {
  const res = await apiFetch(`/api/agents/${agentId}/channels/feishu`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      appId,
      appSecret,
      verificationToken,
      encryptKey,
      useLongConn,
    }),
  });
  return res.json();
}

export async function connectAgentWeCom(
  agentId: string,
  botId: string,
  secret: string,
): Promise<{
  ok: boolean;
  botId?: string;
  error?: string;
}> {
  const res = await apiFetch(`/api/agents/${agentId}/channels/wecom`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ botId, secret }),
  });
  return res.json();
}

export async function disconnectAgentChannel(
  agentId: string,
  type: string,
  accountId: string,
): Promise<{ ok: boolean; error?: string }> {
  const res = await apiFetch(
    `/api/agents/${agentId}/channels/${encodeURIComponent(type)}/${encodeURIComponent(accountId)}`,
    { method: "DELETE" },
  );
  return res.json();
}
