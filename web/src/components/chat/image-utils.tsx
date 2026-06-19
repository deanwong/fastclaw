"use client";

/**
 * chat/image-utils.tsx — Data-URL image extraction utilities.
 *
 * `splitDataImages` is used in ChatMessageList.computeRenderItems to scan
 * tool-call result strings and "float up" any base64 images into the
 * `attachedImages` header of the next agent bubble.  This is a pre-processing
 * step that runs on raw text before it reaches a parser, intentionally kept
 * separate from the rendering layer.
 *
 * The old `renderContentWithDataImages` function (which used splitDataImages
 * to split content and render multiple <ChatMarkdown> instances) has been
 * removed in Phase 4.  Inline data-URL images inside agent message content
 * are now handled entirely within ChatMarkdown via the remarkDataImage AST
 * plugin and the custom `img` component renderer — no string pre-processing
 * required on the render path.
 */

export function splitDataImages(s: string): Array<{ type: "text"; text: string } | { type: "image"; alt: string; src: string }> {
  // Fast path: avoid regex setup when there are no inline data images.
  if (!s.includes("data:image/")) return [{ type: "text", text: s }];
  const out: Array<{ type: "text"; text: string } | { type: "image"; alt: string; src: string }> = [];
  const headerRe = /!\[([^\]]*?)\]\s*\(\s*<?\s*(data:image\/[a-z0-9.+-]+;base64,)/gi;
  let lastIdx = 0;
  let m: RegExpExecArray | null;
  while ((m = headerRe.exec(s)) !== null) {
    const alt = m[1];
    const dataPrefix = m[2];
    // Consume base64 body: A–Z a–z 0–9 + / = and any whitespace.
    let cursor = m.index + m[0].length;
    while (cursor < s.length && /[A-Za-z0-9+/=\s]/.test(s[cursor])) cursor++;
    const rawBody = s.slice(m.index + m[0].length, cursor);
    const body = rawBody.replace(/\s+/g, "");
    if (!body) continue;
    const src = dataPrefix + body;
    // Step past optional `>` and `)` closers (or accept truncation).
    let after = cursor;
    while (after < s.length && /[\s>]/.test(s[after])) after++;
    if (s[after] === ")") after++;

    if (m.index > lastIdx) out.push({ type: "text", text: s.slice(lastIdx, m.index) });
    out.push({ type: "image", alt, src });
    lastIdx = after;
    headerRe.lastIndex = after;
  }
  if (lastIdx < s.length) out.push({ type: "text", text: s.slice(lastIdx) });
  return out;
}

