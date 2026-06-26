export const HIDDEN_CHANNEL_TYPES = [
  "discord",
  "line",
  "slack",
  "telegram",
  "wechat",
] as const;

const HIDDEN_CHANNEL_SET = new Set<string>(HIDDEN_CHANNEL_TYPES);

export function isChannelVisible(type: string): boolean {
  return !HIDDEN_CHANNEL_SET.has(type);
}

export function filterVisibleChannels<T extends { type: string }>(channels: T[]): T[] {
  return channels.filter((channel) => isChannelVisible(channel.type));
}
