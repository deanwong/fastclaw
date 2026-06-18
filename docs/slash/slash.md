Optimized tool selection先从 slash 命令的统一入口查起，先定位“注册/解析/分发”的主链路，再沿着执行路径往下追到事件回写和前端/CLI 展示。

Read [](file:///memories/)

Searched for regex `slash|/help|/new|/compact|/skill|Register.*slash|Slash` (`fastclaw`), 200 results

Read skill [using-superpowers](file:///home/caoxiao/.claude/skills/using-superpowers/SKILL.md?vscodeLinkType%3Dskill)

我已经确认需要按“架构分析”的方式来做，不是只看某几个 handler。下一步会把 slash 命令的注册点、会话入口和聊天主循环三段拼起来。

Searched for regex `slash command|slashcmd|HandleSlash|ProcessSlash|/new|/reset|/help|/compact|/skill|/model|/agent|/clear` (`fastclaw` · `internal/**`), 200 results

Searched for regex `slash command|slash|/new|/reset|/help|/compact|/skill|/model|/agent|/clear` (`fastclaw` · `docs/**`), 200 results

Searched for regex `slash command|slash|/new|/reset|/help|/compact|/skill|/model|/agent|/clear` (`fastclaw` · `web/src/**`), 200 results

Read skill [analyzing-architecture](file:///home/caoxiao/.vscode-server/extensions/vscjava.migrate-java-to-azure-1.21.0-linux-x64/skills/analyzing-architecture/SKILL.md?vscodeLinkType%3Dskill)

入口已经收敛到一组关键文件了：前端输入菜单、各 channel 入口、agent 的 handleSlashCommand，以及个别命令对 session/goal/store 的落库逻辑。现在开始逐段读实现，整理成一条端到端链路。

Searched for files matching `fastclaw` · `internal/agent/*slash*.go`, 3 matches

Read [](file:///home/caoxiao/hack/fastclaw/docs/source-guide-chat-loop-sandbox.md#630-630), lines 630 to 710

Read [](file:///home/caoxiao/hack/fastclaw/internal/channels/discord.go#70-70), lines 70 to 280

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#110-110), lines 110 to 220

命令集合已经能确认一部分，但前端菜单并不等于真实后端能力。接下来直接读后端 dispatch 表，确认哪些命令真正在 agent 层生效、哪些只在某些 channel 暴露。

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/slash.go#1-1), lines 1 to 420

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/slash_goal.go)

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/loop.go#1780-1780), lines 1780 to 1885

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/loop.go#2650-2650), lines 2650 to 2735

后端 dispatch 表已经出来了，当前真实命令比前端菜单多了 `/plan` 和 `/whoami`，而菜单里没露出 `/start`。我继续把每个命令的副作用、存储层和事件层补齐。

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/slash.go#420-420), lines 420 to 537

Read [](file:///home/caoxiao/hack/fastclaw/internal/session/manager.go#1-1), lines 1 to 430

Read [](file:///home/caoxiao/hack/fastclaw/internal/channels/base.go#1-1), lines 1 to 220

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/events.go)

现在还差两段没有补全：请求是怎么进入 agent 的，以及结果怎么返回给 Web/IM。把这两段补上之后，就能把“输入侧 → 分发 → 命令执行 → 输出侧/持久化”完整串起来。

Searched for regex `HandleWebChatStream|HandleWebChat|messageBus\.Inbound|dispatchOutbound|Inbound <-|Outbound <-|turn_pending|/api/chat|/api/agents/.*/chat|chatStream` (`fastclaw` · `internal/**`), 131 results

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/manager.go#1-1), lines 1 to 360

Read [](file:///home/caoxiao/hack/fastclaw/internal/gateway/gateway.go#1-1), lines 1 to 320

Read [](file:///home/caoxiao/hack/fastclaw/internal/setup/handlers.go#1-1), lines 1 to 360

Web 入口和 agent 装配点已经定位。还需要把 `POST /api/chat/stream`、`bus.Inbound` 消费、以及 IM 的 outbound 回写串上，否则链路还不完整。

Read [](file:///home/caoxiao/hack/fastclaw/internal/setup/handlers.go#920-920), lines 920 to 1215

Read [](file:///home/caoxiao/hack/fastclaw/internal/gateway/gateway.go#320-320), lines 320 to 560

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/loop.go#440-440), lines 440 to 560

Read [](file:///home/caoxiao/hack/fastclaw/internal/channels/manager.go#200-200), lines 200 to 320

核心的 Web SSE 逻辑已经清楚了。为了把会话 key、project/chat 归属和老 session 兼容讲明白，我再补一下 `recoverWebTriple` 和总线消费入口。

Searched for regex `processInbound|routeInbound|case msg := <-.*Inbound|HandleMessage\(|Submit\(|SteerInbound|InboundMessage` (`fastclaw` · `internal/gateway/**`), 30 results

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/loop.go#560-560), lines 560 to 760

Read [](file:///home/caoxiao/hack/fastclaw/internal/bus/bus.go)

Read [](file:///home/caoxiao/hack/fastclaw/internal/channels/telegram.go#70-70), lines 70 to 250

Telegram 也走了原生命令注册，这说明“slash 命令”不仅是纯文本前缀，还包括平台层原生 command menu。把 Telegram/Discord 的差异补完后，命令入口侧就完整了。

Read [](file:///home/caoxiao/hack/fastclaw/internal/channels/telegram.go#250-250), lines 250 to 360

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#680-680), lines 680 to 840

Read [](file:///home/caoxiao/hack/fastclaw/internal/gateway/routing.go#1-1), lines 1 to 340

Read [](file:///home/caoxiao/hack/fastclaw/internal/setup/server.go#240-240), lines 240 to 290

有个值得注意的点：`/retry` 在 slash handler 里看起来只改了 session 并回了一句确认文本，我要确认它后面有没有真的重新触发一次推理，否则这条链路会和命令描述不一致。

Searched for regex `slashRetry\(|Retrying:|/retry` (`fastclaw`), 22 results

Searched for regex `slashPlan\(|turn_pending|continuationQueued|messageBus.Inbound <- out|TryFireContinuation` (`fastclaw` · `internal/agent/**`), 41 results

Searched for regex `writeSlashCommandChannels|admins\.|splitReplies|planMode` (`fastclaw` · `internal/**`), 120 results

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/slash_goal_test.go)

命令集合本身现在也出现了“多套清单”：后端真实支持、Web 斜杠菜单、Telegram/Discord 原生命令集并不完全一致。我把这些差异源头也核掉，避免分析时把“可输入”误当成“可发现”。

Searched for regex `registerCommands\(|SetMyCommands|ApplicationCommandBulkOverwrite|BUILTIN_COMMANDS|slashHelp\(|case "/plan"|case "/goal"|case "/whoami"|case "/start"` (`fastclaw` · `{internal,web/src}/**`), 14 results

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/loop.go#1530-1530), lines 1530 to 1715

Read [](file:///home/caoxiao/hack/fastclaw/internal/config/config.go#560-560), lines 560 to 610

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/goal/continue.go)

为了把 `/undo`、`/retry`、`/compact` 说准，我再补一层 session 原语：这些命令到底依赖 snapshot、ReplaceMessages 还是 provider 压缩。这样每条命令的真实副作用就能落到代码级别。

Searched for regex `func \(s \*Session\) (Snapshot|Undo|ReplaceMessages|Append|BeginTurn|PushSteerIfActive|HasSnapshot|GetMessages)` (`fastclaw` · `internal/session/manager.go`), 9 results

Searched for regex `Snapshot\(|BeginTurn\(|ReplaceMessages\(|Undo\(|CompactMessages\(` (`fastclaw` · `internal/agent/loop.go`), 6 results

Read [](file:///home/caoxiao/hack/fastclaw/internal/session/manager.go#430-430), lines 430 to 760

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/compaction.go)

`/undo` 和 `/retry` 的 session 原语已经找到。我还要核对 snapshot 是在正常对话哪一步生成的，不然很难判断 `/undo` 回退的粒度。

Searched for regex `Snapshot\(\)|HasSnapshot\(|Undo\(` (`fastclaw` · `internal/agent/**`), 12 results

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/loop.go#1888-1888), lines 1888 to 2055

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/loop.go#2730-2730), lines 2730 to 2870

Read [](file:///home/caoxiao/hack/fastclaw/internal/session/manager.go#900-900), lines 900 to 938

Web 对 `/new` 有一条特殊短路：后端不会直接清库，而是回一个保留字让前端切 session。我把这段前端消费逻辑也补上，避免把 Web 和 IM 的行为混为一类。

Searched for regex ``__NEW_SESSION__|sendChatStream\(|POST /api/chat/stream|router.replace\(`/agents/.*/chat/|window.history.replaceState`` (`fastclaw` · `web/src/**`), 9 results

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#1320-1320), lines 1320 to 1460

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#2040-2040), lines 2040 to 2145

Read [](file:///home/caoxiao/hack/fastclaw/web/src/lib/api.ts#1999-1999), lines 1999 to 1999

前端侧对 `__NEW_SESSION__` 的特殊处理已经确认，接着把 `sendChatStream` 的实际请求形状补全，这样 Web 入口就闭环了。

Read [](file:///home/caoxiao/hack/fastclaw/web/src/lib/api.ts#1060-1060), lines 1060 to 1145

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#1490-1490), lines 1490 to 1610

Read [](file:///home/caoxiao/hack/fastclaw/internal/channels/feishu.go#430-430), lines 430 to 500

Read [](file:///home/caoxiao/hack/fastclaw/internal/channels/slack.go#180-180), lines 180 to 213

我还差一小段：`handleNewChat()` 怎么重置当前 Web 会话 ID。这个决定了 `/new` 在 Web 上是“清空当前 session”还是“切到新的 session”。

Searched for regex `const handleNewChat|function handleNewChat|handleNewChat = useCallback|handleNewChat\(` (`fastclaw` · `web/src/components/chat-screen.tsx`), 2 results

Searched for regex `newSid|randomUUID|sessionId =|useMemo\(.*sessionId` (`fastclaw` · `web/src/components/chat-screen.tsx`), no results

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#1988-1988), lines 1988 to 2038

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#1360-1360), lines 1360 to 1390

Web 这里已经够用了：`/new` 实际是切到新 `sessionId`，不是原地清历史。我再把会话 ID 的生成和历史绑定一句话核掉，然后可以开始整理最终链路图。

Searched for regex `generateSessionId\(|function generateSessionId|const generateSessionId` (`fastclaw` · `web/src/components/chat-screen.tsx`), 4 results

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#1-1), lines 1 to 110

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/loop.go#3138-3138), lines 3138 to 3438

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/sdkbridge.go#1-1), lines 1 to 220

会话 ID 生成点也有了。现在链路材料基本齐了，我最后补一个视角：列出“命令真值表”，把后端支持、Web 菜单展示、Telegram/Discord 原生命令暴露分开说明。

Searched for regex `case "/[a-z]+"` (`fastclaw` · `internal/agent/slash.go`), 15 results

Searched for regex `Name: "[a-z]+"|Command: "[a-z]+"` (`fastclaw` · `internal/channels/{discord.go,telegram.go}`), 23 results

Searched for regex `name: "[a-z]+"` (`fastclaw` · `web/src/components/chat-screen.tsx`), 13 results

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#320-320), lines 320 to 340

我发现一个潜在矛盾：agent 端支持用 session key 复原到非 web channel，但前端注释又说 IM 会话不能反向发送。我核一下 UI 是否真的禁用了在 IM 历史里输入 slash。

Searched for regex `channel\?\.===? ?"web"|channel !== "web"|cannot compose|read-only|IM channels have no reverse-send path|composing into this session` (`fastclaw` · `web/src/components/chat-screen.tsx`), 10 results

Searched for regex ``chatId travel with the listing|only `web` is|reverse-send path`` (`fastclaw` · `web/src/components/chat-screen.tsx`), 3 results

Searched for regex `session\.channel|activeSession\.channel|selectedSession.*channel|channelLabel\(|readOnlyComposer|canSend` (`fastclaw` · `web/src/components/chat-screen.tsx`), 3 results

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#600-600), lines 600 to 700

UI 确实把非 Web 会话设成只读。我把这一段状态计算和 placeholder 一起拿出来，这样可以准确说明“slash 能不能从 Web 回发到 IM 会话”。

Searched for regex `resolveSessionKey|LookupSessionTriple|handleChatHistory|currentChannel` (`fastclaw` · `{internal/setup,web/src/components}/**`), 8 results

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#1090-1090), lines 1090 to 1135

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#2538-2538), lines 2538 to 2665

Read [](file:///home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#2448-2448), lines 2448 to 2485

我又发现一个值得核实的点：`/personality` 是直接写本地 `SOUL.md`，而这个仓库很多身份文件其实走 store-backed 读取。我确认一下 system prompt 到底从哪儿取 `SOUL.md`，避免把“切人格”说错。

Searched for regex `SOUL\.md|loadFile\(|BuildSystemPromptAs|store.*SOUL|IDENTITY\.md` (`fastclaw` · `internal/agent/**`), 160 results

Searched for regex `os\.WriteFile\(destPath|filepath\.Join\(a\.homePath, "SOUL\.md"\)|WriteIdentity|SaveSystem` (`fastclaw` · `internal/**`), 4 results

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/context.go#1-1), lines 1 to 260

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/context.go#900-900), lines 900 to 988

我还要核一个很关键的环节：`/plan` 是把原消息 republish 回 `bus.Inbound`，如果 dedup 逻辑拿相同 `MessageID` 去重，续发消息可能会在 gateway 被吞掉。这个值得确认。

Searched for regex `SourceGoalContext|Source.*Goal|Source.*plan|SourceUser` (`fastclaw` · `internal/gateway/**`), no results

Searched for regex `MessageID.*dedup|isDuplicate\(|dedup.*MessageID` (`fastclaw` · `internal/**`), 3 results

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/goal/continue.go)

Read [](file:///home/caoxiao/hack/fastclaw/internal/gateway/dedup.go)

`/goal` 的后半段不是一次 continuation 就结束，它还会在 post-turn hook 里继续自驱。我把这个闭环补上，不然 `/goal` 只看第一次入队是不完整的。

Searched for regex `goalTriggerHook|WireGoals\(|update_goal|StatusComplete|StatusPaused|BudgetLimited` (`fastclaw` · `internal/agent/**`), 88 results

Searched for regex `runPostTurn\(|PostTurn` (`fastclaw` · `internal/agent/loop.go`), 25 results

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/loop.go#800-800), lines 800 to 875

Read [](file:///home/caoxiao/hack/fastclaw/internal/agent/goal_hook.go)

材料足够了。我不再继续扩散搜索，接下来直接给你整理成“从输入到输出”的完整 slash 命令链路，并把各命令的真实行为和几处实现差异点标出来。

先给结论：这个仓库里 `/slash` 命令不是单独的一套“协议栈”，而是复用普通消息链路，只是在 agent 主循环最前面插了一个本地分流器 `handleSlashCommand`。所以它的完整链路可以概括为：

1. 输入侧把 slash 变成一条普通 `InboundMessage`
2. 进入统一路由与会话解析
3. 到 agent 的 `HandleMessage` / `HandleWebChatStream`
4. 在真正进入 ReAct/tool loop 前，优先执行 `handleSlashCommand`
5. 命令要么本地同步返回，要么改 session/store，要么再反向投递一条新的 `bus.Inbound`
6. 结果通过 SSE、Web UI、或 IM outbound 通道返回

下面按“前到后”拆开。

**1. 入口层**
Web 端并没有单独的 slash API。输入框只是做了一个本地 `/` 菜单补全，把命令名插回文本框，最终仍然走 `POST /api/chat/stream` 或 `POST /api/chat`。相关代码在 [web/src/components/chat-screen.tsx]( /home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#L114 )、[web/src/components/chat-screen.tsx]( /home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#L680 )、[web/src/lib/api.ts]( /home/caoxiao/hack/fastclaw/web/src/lib/api.ts#L1076 )。

IM 侧分两类：

- 纯文本 slash：用户直接发 `/new`、`/status` 之类，channel adapter 直接塞进 `bus.Inbound`
- 平台原生命令菜单：Telegram/Discord 会预注册 bot commands，平台点击后仍会被转换成 `/<cmd> <args>` 的普通文本再入总线

Discord 在 [internal/channels/discord.go]( /home/caoxiao/hack/fastclaw/internal/channels/discord.go#L102 ) 注册命令，在 [internal/channels/discord.go]( /home/caoxiao/hack/fastclaw/internal/channels/discord.go#L165 ) 把 interaction 转成 `InboundMessage`。Telegram 在 [internal/channels/telegram.go]( /home/caoxiao/hack/fastclaw/internal/channels/telegram.go#L242 ) 注册命令，普通消息和 callback 都走 `bus.Inbound`，见 [internal/channels/telegram.go]( /home/caoxiao/hack/fastclaw/internal/channels/telegram.go#L90 ) 和 [internal/channels/telegram.go]( /home/caoxiao/hack/fastclaw/internal/channels/telegram.go#L213 )。Slack/Feishu/其他 IM 没有独立 slash 分发器，仍然只是文本消息入总线，见 [internal/channels/slack.go]( /home/caoxiao/hack/fastclaw/internal/channels/slack.go#L180 )、[internal/channels/feishu.go]( /home/caoxiao/hack/fastclaw/internal/channels/feishu.go#L430 )。

**2. 总线路由层**
所有 IM slash 最终都进 `bus.Inbound`。统一结构定义在 [internal/bus/bus.go]( /home/caoxiao/hack/fastclaw/internal/bus/bus.go#L21 )。Gateway 的消费入口是 [internal/gateway/routing.go]( /home/caoxiao/hack/fastclaw/internal/gateway/routing.go#L35 ) `processInbound`，它会：

- 解析 owner user
- 做 dedup
- 把平台侧用户 ID 归一成 FastClaw 的 chatter user
- 按 DM / group 分流
- 最后把消息提交给 task queue 或直接 steer 到正在运行的 turn

DM 路径在 [internal/gateway/routing.go]( /home/caoxiao/hack/fastclaw/internal/gateway/routing.go#L202 )，group 路径在 [internal/gateway/routing.go]( /home/caoxiao/hack/fastclaw/internal/gateway/routing.go#L224 )。这里 slash 没有特殊待遇，它和普通消息在路由层完全一样。

Web 路径不经过 `processInbound`。它直接在 HTTP handler 里 resolve agent 后调用 agent 方法：`handleChat` 走 [internal/setup/handlers.go]( /home/caoxiao/hack/fastclaw/internal/setup/handlers.go#L920 )，`handleChatStream` 走 [internal/setup/handlers.go]( /home/caoxiao/hack/fastclaw/internal/setup/handlers.go#L1000 )，再进 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L453 ) `HandleWebChat` 或 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L483 ) `HandleWebChatStream`。

**3. Web 会话恢复与 session 定位**
Web 的 `sessionId` 既可能是一个真正的 `session_key`，也可能只是一个新聊天临时 ID。agent 用 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L560 ) `recoverWebTriple` 恢复 `(channel, accountID, chatID, projectID)`。逻辑是：

- 如果这个 token 已经是现存 session_key，就反查真实 triple
- 否则把它当成新 web chat 的 chatID

这一点很重要，因为 slash 的 session 级副作用都建立在这里。Session manager 的主动 session 解析、`/new` 新开分支、web 和 IM 的 key 策略定义在 [internal/session/manager.go]( /home/caoxiao/hack/fastclaw/internal/session/manager.go#L105 )、[internal/session/manager.go]( /home/caoxiao/hack/fastclaw/internal/session/manager.go#L212 )、[internal/session/manager.go]( /home/caoxiao/hack/fastclaw/internal/session/manager.go#L336 )。

**4. 真正的 slash 分流点**
slash 命令的核心只有一个入口： [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L26 ) `handleSlashCommand`。

它在两个主处理路径里都被最早调用：

- 非流式在 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L1804 )
- 流式在 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L2675 )

也就是说 slash 会在以下事情之前被处理：

- plan mode 判定
- skill refresh
- system prompt 构建
- session user message append
- provider.Chat / ChatStream
- tool loop

这就是为什么绝大多数 slash 都是“本地即时命令”，根本不进模型。

**5. 命令解析与权限门**
`handleSlashCommand` 的解析规则很简单：

- `TrimSpace`
- 必须以 `/` 开头
- `strings.Fields` 切分
- 命令名转小写
- 去掉 Telegram/Discord 风格的 `@botname` 后缀，如 `/status@mybot`

见 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L31 )。

写类命令会先过 owner/admin gate。写命令集合定义在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L144 )：

- `/new`
- `/reset`
- `/undo`
- `/retry`
- `/compact`
- `/model`
- `/personality`

权限判断在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L160 ) `isAdminChatter`：

- web / `api`：`msg.UserID == ownerUserID`
- IM：查 `agent.json` / `AgentFileConfig.Admins[channel]`
- IM 上如果没配置 allowlist，则默认放开，兼容历史行为

配置定义在 [internal/config/config.go]( /home/caoxiao/hack/fastclaw/internal/config/config.go#L585 )。

**6. 后端真实支持的 slash 命令**
后端真实 dispatch 表在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L57 )，当前支持：

- `/start`
- `/new`
- `/reset`
- `/retry`
- `/undo`
- `/compact`
- `/status`
- `/usage`
- `/insights`
- `/personality`
- `/model`
- `/goal`
- `/plan`
- `/help`
- `/version`
- `/whoami`

这里有三个重要差异：

- Web 斜杠菜单没有 `/plan`、`/whoami`、`/start`，见 [web/src/components/chat-screen.tsx]( /home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#L118 )
- Telegram/Discord 原生命令菜单也没有 `/goal`、`/plan`、`/reset`
- 但这些命令如果用户手打文本，后端仍然支持

所以“能执行”和“前端/平台是否露出入口”不是一回事。

**7. 各命令的真实副作用**
`/new` 和 `/reset`
在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L63 )。先清掉旧 session 绑定的 goal，再分 channel 处理：

- Web：不直接删会话，返回特殊字符串 `__NEW_SESSION__`
- IM：调用 [internal/session/manager.go]( /home/caoxiao/hack/fastclaw/internal/session/manager.go#L336 ) `OpenNewSession`，在同一 `(channel, account, chat)` 下 mint 一个新 session row

Web 端收到 `__NEW_SESSION__` 后会本地生成新 `sessionId`，重置 store，并把 URL 切回 `/agents/<id>/chat/`，见 [web/src/components/chat-screen.tsx]( /home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#L1548 ) 和 [web/src/components/chat-screen.tsx]( /home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#L2010 )。所以 Web 上 `/new` 的本质是“切到新 session”，不是原地清空当前 row。

`/undo`
在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L227 )。优先用 session snapshot 回滚，否则手工裁掉尾部的 assistant + 对应 user。底层原语在 [internal/session/manager.go]( /home/caoxiao/hack/fastclaw/internal/session/manager.go#L910 )、[internal/session/manager.go]( /home/caoxiao/hack/fastclaw/internal/session/manager.go#L918 )、[internal/session/manager.go]( /home/caoxiao/hack/fastclaw/internal/session/manager.go#L561 )。

注意这里 snapshot 目前主要在 `/retry` 里显式打，而不是每个普通 turn 都自动打。

`/retry`
在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L191 )。它会：

- 找到最后一个 user message
- `sess.Snapshot()`
- `sess.ReplaceMessages(msgs[:lastUserIdx])`

但它没有像 `/plan` 或 `/goal` 那样重新投递消息，也没有直接再次调用 `HandleMessage`。当前实现只返回一条确认文本 `Retrying: ...`。所以代码与 help 文案的“Re-run last message”并不完全一致，更准确地说它现在是“把历史裁回最后一条用户消息之前，并提示重试”，没有真正自动续跑。这是当前链路里最值得注意的行为差异。

`/compact`
在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L252 )。它直接取当前 session messages 调 [internal/agent/compaction.go]( /home/caoxiao/hack/fastclaw/internal/agent/compaction.go#L39 ) `CompactMessages`，成功后 `ReplaceMessages`。其策略是：

- token 超阈值才压缩
- 先裁旧 tool result
- 还不够再调用 LLM 总结旧消息
- 全量原始历史先写到 `memory/logs`

`/status`、`/usage`、`/insights`
都是纯本地读取：
[internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L273 )、
[internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L298 )、
[internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L330 )。

`/model`
在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L424 )。只是把 agent 运行时内存里的 `a.model` 直接改掉，没有看到立即持久化到配置存储的逻辑，所以它更像 runtime session/instance 级切换。

`/personality`
列出 preset 在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L380 )，切换在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L401 )。当前实现是直接把 `SOUL-<name>.md` 复制到 `a.homePath/SOUL.md`。

这里有个架构细节：system prompt 读取 identity 文件优先走 store-backed loader，再回退本地文件系统，见 [internal/agent/context.go]( /home/caoxiao/hack/fastclaw/internal/agent/context.go#L952 )。所以在 cloud/store-backed 部署里，这个 slash 的文件级写法和“identity files 由 store 管理”的主路径并不完全一致，至少从链路上看它不是通过统一的 identity-file store 写入的。

`/goal`
调度在 [internal/agent/slash_goal.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash_goal.go#L18 )。它支持：

- `/goal <objective>` 创建
- `/goal` 查看
- `/goal pause`
- `/goal resume`
- `/goal clear`

创建和 resume 成功后不会只回文本，而是会调用 [internal/agent/goal/continue.go]( /home/caoxiao/hack/fastclaw/internal/agent/goal/continue.go#L26 ) `TryFireContinuation`，最终往 `bus.Inbound` 发布一条新的 runtime 消息，`Source=goal_context`，见 [internal/agent/goal/continue.go]( /home/caoxiao/hack/fastclaw/internal/agent/goal/continue.go#L58 )。这就是 slash 命令进入“异步自驱链”的地方。

之后每个 turn 结束，PostTurn hook 会再看是否需要继续推进 goal，注册点在 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L802 ) `WireGoals`，触发逻辑在 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L838 ) `goalTriggerHook`。也就是说 `/goal` 的完整链路不是“一次 slash”，而是“slash 创建状态 + bus 续发 + PostTurn 自循环”。

`/plan`
在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L503 )。它会把原消息改写为普通文本任务，把 `params.planMode = true`，再 republish 到 `messageBus.Inbound`，同时把当前 slash turn 标记为 `continuationQueued`。真正的计划模式执行逻辑在 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L1538 )、[internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L1642 )：

- tools 被禁用
- 注入 plan-mode system prompt
- 让模型只输出 plan
- assistant message metadata 标 `planMode=true`

因为 republish 的消息 `MessageID` 为空或不用于 Web，这条链路不会被 gateway dedup 吞掉；dedup 对没有 MessageID 的 DM 消息直接放行，见 [internal/gateway/dedup.go]( /home/caoxiao/hack/fastclaw/internal/gateway/dedup.go#L46 )。

`/help`、`/version`、`/whoami`、`/start`
都是本地即时返回，help 文案在 [internal/agent/slash.go]( /home/caoxiao/hack/fastclaw/internal/agent/slash.go#L459 )。

**8. slash 结果如何回到客户端**
这里分三种。

第一种，本地同步 slash。
例如 `/status`、`/help`、`/version`。`handleSlashCommand` 返回 `handled=true` 且带 `reply`。主循环在 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L1815 ) 或 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L2675 ) 直接发一个 `content` 事件，然后 `done`。根本不进模型。

第二种，silent slash + continuation。
例如 `/goal <...>`、`/goal resume`、`/plan ...`。这类命令返回 `continuationQueued=true`。主循环不发 `done`，而是发 `turn_pending`，见 [internal/agent/loop.go]( /home/caoxiao/hack/fastclaw/internal/agent/loop.go#L1810 )。Web SSE handler 会继续保持连接，等待后续由 republish 消息触发的新 turn 真正输出内容，见 [internal/setup/handlers.go]( /home/caoxiao/hack/fastclaw/internal/setup/handlers.go#L1076 )。

第三种，IM 最终文本回发。
IM slash 的最终 reply 走 task queue / outbound bus / channel adapter。outbound fanout 在 [internal/channels/manager.go]( /home/caoxiao/hack/fastclaw/internal/channels/manager.go#L243 )。如果文本里带 `SplitMessageMarker` 并且 agent 允许 split，就会拆成多条消息顺序发送。

**9. Web 专有约束**
Web UI 只允许对 `channel == "web"` 的会话继续输入。当前打开的是 IM 历史会话时，composer 会被锁成只读，见 [web/src/components/chat-screen.tsx]( /home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#L1103 )、[web/src/components/chat-screen.tsx]( /home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#L2448 )、[web/src/components/chat-screen.tsx]( /home/caoxiao/hack/fastclaw/web/src/components/chat-screen.tsx#L2538 )。

这意味着：
- Web 页面可以查看 IM 会话历史
- 但不能从 Web 往 IM 会话发送 slash 或普通消息
- IM slash 必须从原渠道发起

虽然 agent 的 `recoverWebTriple` 理论上能恢复到非 web session triple，但 UI 故意不让你这么做。

**10. 这条链路里几个最关键的实现差异**
第一，slash 菜单、平台原生命令、后端真实能力不一致。后端是权威，UI/平台只是入口层子集。

第二，`/retry` 当前实现并不会真正自动重新触发一次推理，只是修剪历史并提示。这和描述不完全一致。

第三，`/new` 在 Web 和 IM 行为不同：
- IM 是真正 `OpenNewSession`
- Web 是返回 `__NEW_SESSION__`，由前端切到新 sessionId

第四，`/goal` 和 `/plan` 不是“本地同步命令”，而是“slash 作为触发器，再投递新 inbound turn”的两段式链路。

第五，`/personality` 当前是文件复制式实现，和 store-backed identity 文件主路径并不完全统一。

**11. 如果按代码链路给一个最小“总图”**
可以把 slash 看成这条路径：

```mermaid
flowchart LR
A[Web Composer or IM Native/Text Slash] --> B[InboundMessage]
B --> C{Web direct call or Gateway bus route}
C -->|Web| D[HandleWebChat/HandleWebChatStream]
C -->|IM| E[Gateway processInbound -> taskQueue]
E --> F[Agent HandleMessage]
D --> F
F --> G[handleSlashCommand]
G -->|local reply| H[emit content/done]
G -->|mutate session/store| I[Session/Goal/Config side effects]
G -->|queue continuation| J[bus.Inbound turn_pending]
J --> C
F -->|not slash| K[normal ReAct/tool loop]
K --> L[SSE or Outbound channel]
```

如果你要继续深挖，我建议下一步选一个具体命令做时序图。我建议优先看两类：

1. `/goal`，因为它最复杂，涉及 slash、store、hook、bus 二次投递、自驱 continuation
2. `/new`，因为它最能体现 Web 与 IM 两条链路的差异

如果你要，我下一条可以直接给你一份“所有 slash 命令真值表”，逐项列出：
1. 入口是否在 Web 菜单可见
2. 是否在 Telegram/Discord 原生命令可见
3. 是否 owner/admin gated
4. 是否进入模型
5. 是否改 session/store
6. 是否会 republish 新 inbound
7. Web 与 IM 是否行为不同