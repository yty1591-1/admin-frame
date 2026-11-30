# 镜像仓库保留策略（REL-D02 / RELS-19）

> 适用于 Harbor / GHCR / 自建 registry。本文不是建议，是**可直接照做的配置表**：
> 每一项都给出参数值、理由和验收方式。改完按 §4 自检，通过后把 REL-D02 从挂账表移除。

---

## 1. 为什么需要保留策略

镜像流水线每次 push 都会产生一个 `sha-<短commit>` 标签（`image.yml` 的 metadata-action）。
主干每天几十次提交就是几十个镜像，每个多架构镜像约 300~800MB。不定策略的后果：

| 现象 | 后果 |
|---|---|
| `sha-*` 无限累积 | 磁盘打满 → registry 拒绝写入 → **所有发版同时失败** |
| 保留期过长 | 备份体积与恢复时间线性增长；漏洞镜像长期可被拉取 |
| 保留期过短 | 回滚时发现要回滚的版本已被清理 |

关键点：**`sha-*` 是可丢弃产物，`v*`（发版）不是**。两者不能用同一套策略。

---

## 2. Harbor：按规则表配置

路径：`项目 → 目标项目 → 策略 → 标签保留`

### 2.1 候选项目（`candidate` / 或现用的 `admin_frame`）

| # | 规则 | 值 | 理由 |
|---|---|---|---|
| 1 | 保留最近推送的 N 个镜像 | **30** | 覆盖约 2 周的回滚窗口（主干日均 15~20 次构建） |
| 2 | 保留匹配 `v*` 的镜像 | **永久**（不设上限，或上限 200） | 发版产物不得被自动清理，回滚依赖它 |
| 3 | 保留匹配 `sha-*` 的镜像 | **最近 10 个** | 只用于追查最近几次构建；更早的没有追溯价值 |
| 4 | 排除匹配 `.*-dirty$` | 保留 | 本地脏构建不应进入 registry；出现即为流程异常，留证据而非静默清掉 |

> 规则按序号**从上到下**匹配，第一条命中即生效。因此：
> `v*` 必须排在 `sha-*` **之前**，否则 `sha-` 规则可能先命中（Harbor 的规则是「保留匹配项」语义，
> 顺序错了会把发版镜像当可丢弃产物清理）。

### 2.2 生产项目（`prod`）

| # | 规则 | 值 | 理由 |
|---|---|---|---|
| 1 | 保留匹配 `v*` 的镜像 | **永久** | 生产回滚的唯一依据 |
| 2 | 其余 | **不保留**（即：除 `v*` 外一律清理） | 生产项目里不应出现非发版对象；出现即为 promote 流程异常 |

生产项目**不配置**「保留最近 N 个」这类基于时间的规则：生产镜像的保留必须由发布事件
（`v*` 打标）驱动，而不是「最近推送」。时间驱动的规则会在流量低谷期错误清理可用版本。

### 2.3 保留期（Retention days，与上面的「保留个数」二选一或并用）

Harbor 的「保留天数」与「保留最近 N 个」是两个独立策略，会同时生效（先到期先删）。
建议**只用其中一个维度**，否则「以为保留了 30 个、实际按天数已经删了」这种冲突很难排查。

本项目取「保留个数」，理由：构建频率不稳定（有人连推 20 次、也有人一周不动），
个数比天数更能表达「要保留多少个可回滚点」。

---

## 3. GHCR（GitHub Container Registry）

GHCR 没有内置保留策略，只有 `gh api` 管理 package version。可用下面这条最小实现：

```bash
# 删除 nginx 之外的所有 sha-* 版本，保留最近 30 个。
# 注意：GHCR 的 version 列表含 digest 与 tag，需按 tag 过滤后删除。
OWNER=<owner>; PKG=<package>
gh api "/user/packages/container/${PKG}/versions" --paginate \
  -q '.[] | select(.metadata.container.tags[]? | startswith("sha-")) | .id' |
  tail -n +31 |
  while read -r id; do
    gh api -X DELETE "/user/packages/container/${PKG}/versions/${id}"
  done
```

约束：GHCR 的 package version 删除是**不可逆**的，且删除 `sha-*` 不影响 `v*`。
不建议把这段放进 CI 每次跑（误删风险高），应作为独立的定时任务（每周），并先 `--dry-run` 打印待删清单。

---

## 4. 验收（改完必须做）

不验收等于没配。三项都要过：

```bash
# 1) 候选项目：确认 v* 未被清理、sha-* 数量收敛到预期
curl -fsS -u "$USER:$PASS" \
  "https://<harbor>/api/v2.0/projects/<proj>/repositories/<repo>/artifacts?page_size=100" \
  | grep -o '"tags":\[[^]]*\]' | head -40

# 2) 生产项目：确认只剩 v* 对象（不应有 sha-*）
#    若出现 sha-*，说明有人绕过 promote 直接 push，需查流水线

# 3) 跑一次清理任务的 dry-run（Harbor 的策略页有「模拟运行」），
#    确认「将被删除」的清单里没有 v* 标签
```

**最容易被跳过、也最关键的是第 3 项**：规则顺序写错时，dry-run 会明显列出要删 `v*`，
而事后从列表里看不出「曾经有过什么」。上线前必须看一次 dry-run 输出。

---

## 5. 与 REL-D02 的关闭条件

本文完成不代表 REL-D02 关闭。关闭需三者齐备：

| # | 条件 | 本文档提供 | 需人工完成 |
|---|---|---|---|
| 1 | 策略已在 registry 后台配置 | 参数值（§2） | ✅ 按表配置 |
| 2 | 配置结果已验收 | 验收步骤（§4） | ✅ 跑一遍并留输出 |
| 3 | 仓库侧有断言防止策略被静默移除 | `check-release.sh` 断言本文登记了策略参数 | — |

第 3 项的用意：registry 后台配置**不在版本控制里**，没人会发现某天策略被清空。
因此仓库侧至少要能回答「应该配成什么」，让审计有对照物。
配置漂移本身无法由仓库检测（需要 registry 凭据与 API 权限），这一点在
`docs/standards/ci-standards.md` 的挂账说明里已写明，不得宣称「已自动校验」。

---

## 6. 当前状态（2026-11-29）

| 项 | 状态 | 证据 |
|---|---|---|
| 候选 `admin_frame` §2.1 | **已执行** | retention id=`1`：`latestPushedK=30(**)` + `always(v*)` + `latestPushedK=10(sha-*)` + `always(*-dirty)`；替换了原先危险的 `nDaysSinceLastPull=7`（会误删久未拉取的 `v*`） |
| 生产 `admin_frame_prod` §2.2 | **已执行** | 项目 id=`3` 已创建；retention id=`2`：仅 `always(v*)` |
| dry-run 验收 | **已通过** | candidate exec=`276` Success，4 个 repo 均 `retained=total`；prod exec=`277` Success（空项目）；脚本幂等复跑通过 |
| 可复现脚本 | **已加入** | `bash scripts/ci/apply-harbor-retention.sh`（凭据：`HARBOR_USER`/`HARBOR_PASS` 或本机 `docker login`） |
| `check-release.sh` | **已加入** | 断言本文存在且区分 `v*` / `sha-*` |
| REL-D02 | **已关闭** | 后台已配 + dry-run 通过 + 脚本可复现；漂移仍需人工定期跑 `--dry-run-only` |

路径约定（与 `release.yml` `promote_image` 对齐）：

```text
候选：harbor.xiaosu.org.cn/admin_frame/<cmd>
生产：harbor.xiaosu.org.cn/admin_frame_prod/<cmd>
```

Repository variable：`PROD_IMAGE_NAMESPACE=admin_frame_prod`（workflow 默认值已是这个）。
