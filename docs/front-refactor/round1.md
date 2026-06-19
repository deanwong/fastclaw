# 前端工程 Review 与优化计划

> 评审时间：2026-06-19
> 工程底座：Next.js 16 App Router (`output: 'export'` 静态导出) · React 19 · TailwindCSS v4 · shadcn/ui

---

## 关键架构约束（Review 前提）

`next.config.ts` 明确配置了 `output: 'export'`，整个应用在构建时被编译为静态 HTML/JS，**运行时没有 Node.js 服务器**。这一约束对所有优化建议有决定性影响：

- 38 个页面中 36 个使用 `"use client"` 是**正确且必要的**，所有数据必须在客户端通过 API 动态获取
- RSC 服务端直出（SSR）类优化**不适用于本项目**，不应作为优化目标
- `use client` 边界优化的实际收益仅限于**代码分割与 bundle 减小**，而非服务端预取

---

## 一、性能评估

### 1. 渲染瓶颈与长列表性能

- **问题**：核心聊天视图缺少列表虚拟化。随着会话回合增加，DOM 节点持续膨胀；`messageElements = useMemo(...)` 每次重算仍需遍历全量消息并为每条调用 `splitDataImages`，随消息数线性增长。
- **问题**：`ChatScreen` 内有 32 个 `useState`、90 处 Hook 调用，顶层任意状态变更（如 `copiedId`、`input`）都会触发整个组件树的 VDOM diff，周边渲染开销可观。
- **优化**：Phase 2 先拆分组件隔离渲染边界，Phase 3 引入 `react-virtuoso` 虚拟列表。

### 2. `_timeCache` 无限增长 + i18n 断层

- **问题**：`chat-screen.tsx` 顶部的 `_timeCache` 是模块级全局 `Map<number, string>`，无任何回收机制，长时间使用下持续累积键值对。
- **额外问题**：`chat-screen.tsx` 完全未使用 `useLocale`，导致聊天气泡的时间戳**不跟随用户语言/时区设置**，与全应用其他 64 处 `useLocale.formatTime` 行为不一致。
- **优化**：加 Map 上限截断（无需引入新依赖），同时切换为 `useLocale().formatTime` 对齐 i18n。

### 3. Render 阶段正则计算说明

- **现状**：`splitDataImages` 已被顶层 `messageElements = useMemo(() => {...}, [messages])` 保护，不会在无关状态变化时重算，现有处理基本合理。
- **真正的问题**：虚拟化缺失时，所有消息仍被全量遍历；tool call result 中每个字符串也在同一 useMemo 内被扫描，随工具调用次数线性增长。此问题随 Phase 3 虚拟化一并解决，不单独加 useMemo 层。

---

## 二、模块抽象合理性评估

### 1. "上帝组件"严重违背 SRP

- **问题**：`chat-screen.tsx` 达 **3864 行**，单文件承载消息渲染、SSE 流处理、Slash command 补全、文件预览上传、Workspace 面板、FilePreview、SlashMenu 等完全不同关注点的所有逻辑。
- **优化**：建立 `src/components/chat/` 内聚目录，拆分为：
  - `ChatMessageList.tsx` / `ChatMessageBubble.tsx`
  - `ChatComposer.tsx`（输入区 + Slash 扩展）
  - `WorkspacePanel.tsx`、`FilesPanel.tsx`、`FilePreview.tsx`、`SlashMenu.tsx`、`ToolCallGroup.tsx`（已在文件内部定义，提取为独立文件）
  - `hooks/useChatStream.ts`（SSE 流式收发逻辑）

### 2. 类型定义位置不合理

- **问题**：`ChatMessage`、`ProducedFile`、`UserAttachment` 等核心领域类型定义在 `chat-screen.tsx` 内部，`chat-session-store.ts` 中的 `messages` 字段使用 `any[]` 规避类型，store 层类型推导失效。
- **注意**：类型不应迁移至 `chat-session-store.ts`（会造成 store → api 循环依赖），应建立独立的 **`src/types/chat.ts`** 作为公共类型层，store 和 chat-screen 均从此 import。

### 3. API 层过度集中

- **问题**：`src/lib/api.ts` 共 **2016 行、106 个导出函数**，混合了 auth、user、agent、chat、config、skill、plugin、channel、cron 等所有模块，难以按需加载和单独测试。
- **问题**：约 **75% 的 async 函数（106 个中仅 27 个检查 `res.ok`）** 在 HTTP 4xx/5xx 时会把错误 JSON 当正常数据返回，缺乏统一的错误处理边界。
- **优化**：先在 `apiFetch` 层加统一错误处理包装（Phase 1），再按模块拆分（Phase 3）。

### 4. 状态管理层评估

- **评估**：`chatSessionStore` + `useSyncExternalStore` 设计合理，有效解决了多 session 并发流的内容漂移问题，是本项目特定场景下的正确选择。
- **关于 Zustand**：迁移收益有限（主要是 DevTools），且 SSE 流式状态机语义并非 Zustand 的强项。**建议列为可选长期目标，不纳入近期优化计划。**

---

## 三、实现合理性评估

### 1. Markdown 解析的字符串切割 Hack

- **问题**：`splitDataImages` 在渲染前对 base64 图片做字符串手动切割，绕过 Markdown AST，处理逻辑脆弱（手写状态机处理截断 base64、缺失闭合括号等边缘 case）。
- **优化**：编写标准的 **Remark AST Plugin**（`createDataImagePlugin`），在 AST 层识别并替换 `image` 节点，置入 `ChatMarkdown` 的 plugin 列表，彻底替代字符串切割方案。

### 2. 类型系统弱化与 any 滥用

- **问题**：`chat-session-store.ts` 中 `messages: any[]` 加 `eslint-disable` 注释，核心 store 层类型推导完全失效。
- **优化**：见"类型定义位置"条目，建立 `src/types/chat.ts` 后一并修复。

### 3. `localStorage` 无 SSR 守卫（低优先级）

- **问题**：`api.ts` 中 `setAuthToken` / `getAuthToken` 直接访问 `localStorage`，无 `typeof window !== 'undefined'` 守卫。当前静态导出模式下运行正常，但代码本身不健壮。

### 4. RSC 边界（已更正）

原计划中"保持 Page 为 RSC、下推 use client"的建议**不适用于本项目**（静态导出无 SSR 运行时）。实际收益仅为代码分割，应在 Phase 4 以 bundle 分析工具驱动，针对具体大包进行按需拆分。

---

## 四、优化改进计划

建议敏捷迭代推进，每 Phase 结束后构建验证功能不退化。

---

### Phase 1：消除高危隐患与类型补全（Week 1）

**目标**：修复所有影响正确性的低成本问题，不涉及组件拆分。

1. **建立 `src/types/chat.ts` 公共类型层**：将 `ChatMessage`、`ProducedFile`、`UserAttachment` 从 `chat-screen.tsx` 提取至独立类型文件；更新 `chat-session-store.ts` 将 `messages: any[]` 替换为 `messages: ChatMessage[]`，删除 eslint-disable 注释。

2. **修复 `_timeCache` + i18n 断层**：在 `_timeCache` 上增加 Map 上限截断（size > 2000 时清空最早一半），同时将 `chat-screen.tsx` 中所有时间戳格式化调用切换为 `useLocale().formatTime`，对齐全应用 i18n 时间格式。

3. **补齐 `apiFetch` 统一 HTTP 错误处理**：在 `apiFetch` 中对非 2xx 响应统一 throw（携带 status code 和错误 body），让现有 75% 无 `res.ok` 检查的函数获得基础错误保护，减少数据层静默失败。

4. **`localStorage` 守卫**：在 `setAuthToken` / `getAuthToken` 中加 `typeof window !== 'undefined'` 守卫。

5. **`sendChatStream` 提取**：将 `api.ts` 中的 SSE 流处理函数（~100 行）提取为 `src/lib/chat-stream.ts`，减少 `api.ts` 职责范围，为后续模块拆分铺路。

---

### Phase 2：拆分 God Component（Week 2）

**目标**：拆解 `chat-screen.tsx`，建立 `src/components/chat/` 内聚目录。

1. 建立 `src/components/chat/` 目录，将内部已独立定义的大组件提取为独立文件：
   - `FilesPanel.tsx`、`WorkspacePanel.tsx`、`FilePreview.tsx`、`SlashMenu.tsx`、`ToolCallGroup.tsx`、`ToolRoundsBundle.tsx`
2. 将 Composer 相关逻辑（输入框、附件、Slash 扩展、发送按钮）抽离为 `ChatComposer.tsx`。
3. 将消息列表渲染（`messageElements` + 气泡）抽离为 `ChatMessageList.tsx` + `ChatMessageBubble.tsx`。
4. 将 SSE 订阅、消息历史加载、发送逻辑收敛为 `hooks/useChatStream.ts` 自定义 Hook，与渲染层解耦。

---

### Phase 3：虚拟列表与 API 拆分（Week 3）✅ 已完成

**目标**：解决长会话性能瓶颈，拆分 `api.ts` 单体。

1. ✅ **虚拟列表**：新增 `ChatMessageList.tsx`，引入 `react-virtuoso` 4.18.7，只渲染视口内消息，彻底解决长会话 DOM 膨胀问题。新增 `ChatMessageBubble.tsx` 拆出单条消息渲染。`chat-screen.tsx` 从 3824 行压缩至 ~1340 行。

2. ✅ **API 拆分**：将 `lib/api.ts` 拆为 `src/api/` 下 11 个模块（`core.ts`, `auth.ts`, `user.ts`, `agent.ts`, `chat.ts`, `config.ts`, `skill.ts`, `plugin.ts`, `channel.ts`, `workspace.ts`, `usage.ts`）。`lib/api.ts` 改为 barrel re-exporter，零改动兼容现有导入。TypeScript 验证 0 错误。

3. ✅ **普通请求接入 `swr`**：新增 `useAgent.ts`、`useAgents.ts`、`useSkills.ts`、`useChatSessions.ts` SWR hooks；`useChatStream` 移除 `loadSessions`/`sessions` 返回，改用 `invalidateChatSessions` 实现缓存失效。**SSE 流式通道保持现有 `chatSessionStore` 设计，不使用 swr/react-query 替代**（react-query 不原生支持 SSE 流的增量追加语义）。

---

### Phase 4：Markdown AST 重构与 Bundle 优化（Week 4）

**目标**：彻底替换字符串切割 hack，通过 bundle 分析驱动代码分割。

1. **`createDataImagePlugin` Remark 插件**：编写标准 Remark AST Plugin，在 AST `image` 节点层识别 `data:image/` URL，输出自定义渲染节点，置入 `ChatMarkdown` plugin 列表，完全替代 `splitDataImages` + `renderContentWithDataImages` 的字符串切割方案。

2. **Bundle 分析与代码分割**：引入 `@next/bundle-analyzer`，对生产构建产物进行分析，针对体积大的第三方库（如 `katex`、`mermaid.js`、`shiki`）评估是否可做懒加载或动态 import，降低首屏 JS 体积。此处优化目标是**减小 bundle**，而非 RSC 服务端直出（本项目为静态导出，不适用）。
