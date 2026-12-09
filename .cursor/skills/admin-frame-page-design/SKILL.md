---
name: admin-frame-page-design
description: >-
  Applies Admin Frame console page-design prompts for pen.dev and OpenPencil.
  Use when designing, drawing, or reviewing web-admin or web-biz pages,
  screens, or mockups in pen.dev / Pencil / .pen files or OpenPencil, or when
  the user mentions 页面设计, 设计稿, 管理台界面, pen.dev, Pencil 页面,
  OpenPencil 页面, 数字孪生, 孪生监控, 孪生 HUD, HUD 组件, or these prompts.
---

# Admin Frame 页面设计提示词

画 Admin Frame 管理台页面时先读 [prompts.md](prompts.md)，再动手。本技能只约束**画什么**；画布操作按当前工具走：

| 工具 | 怎么动手 |
|------|----------|
| **pen.dev**（`.pen` / MCP `pencil`） | 先 `read_skill()`（必要时再读 `pen-schema.md`、`execute.md`），再用 `get_app_state` / `execute` / `save`；不要用 Read/Grep 直接读 `.pen` |
| **OpenPencil**（`.fig` / MCP `open-pencil`） | 走 `open-pencil` 技能：JSX `render`、变量与组件等 |

提示词原文不要改写。缺业务字段时在规格注释里标「待确认」，不要编造规则。

数字孪生页以工业态势感知 HMI 与专业 3D 视口布局为准，**不要把仓库里既有 OpenPencil 孪生/HUD 稿当作版式或视觉参考**。

## 调用顺序

1. 整段遵守 `prompts.md` 的「系统提示词」。会话内不随页面改写。
2. 用「页面任务提示词」填空，接在系统提示词之后。画数字孪生时改用「数字孪生监控任务提示词」。
3. 按页面类型只追加一段：列表、详情、表单、认证与异常页、数字孪生监控。
4. 画孪生监控时再追加「孪生监控组件提示词」（`AF/Twin*`）；对照「3c 契约能力清单」核对观测/动作无遗漏。
5. 画完用「验收提示词」只改不合格的帧；孪生页额外跑工业规范项与契约覆盖项。
6. 壳层（侧栏、顶栏、多页签）只作参考帧。任务没有要求改壳层时，只画内容区。孪生监控内容区内边距视为 0。
7. 在 **pen.dev 桌面端** 用 `/` 或 `$` 选中本技能后再发需求；在 **Cursor** 经 `pencil` MCP 画稿时同样先读本技能与 `prompts.md`。

## 与实现对照

令牌、壳层尺寸和列表卡片结构以这些文件为准；它们变了就改 `prompts.md`，不要在画面里另起一套：

- `frontend/packages/@core/base/design/src/design-tokens/default.css`
- `frontend/packages/@core/base/design/src/design-tokens/dark.css`
- `frontend/packages/@core/preferences/src/config.ts`
- `frontend/apps/web-admin/src/utils/list-query-form.ts`
- `docs/standards/frontend-standards.md`

数字孪生 / 遥测约束以这些文件为准；话题名与配额冲突时以契约为准，不要在提示词或画面里另造话题表：

- `docs/plans/ros2-interface-contract.md`
- `docs/plans/robotgateway/admin-control-console-plan.md`
- `docs/adr/0022-robot-telemetry-snapshot.md`

孪生版式与视觉原则对齐（写进 `prompts.md`，出图时遵守，勿整段抄进界面）：

- ISA-101 / 高性能 HMI：正常低刺激、饱和色留给异常、颜色非唯一编码、渐进披露（L1–L4）
- ASM 类稀疏显示：少装饰、少动画、突出可行动告警
- 专业孪生视口：场景主导、边缘停靠、一次一块详情、叠加可隐藏（如 realvirtual / Foxglove 分栏习惯）
