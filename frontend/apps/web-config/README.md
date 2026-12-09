# @vben/web-config

配置中心独立前端（对齐 `designs/config-center/config-center.pen`）。

## 能力

- 概览 / 配置项（按命名空间分组编辑）/ 发布单 / 版本 / 审计
- 密钥深度抽屉（概览 / 版本 / 授权 / 访问）+ 轮换 / 授权居中弹窗
- 数据来自内存 mock，键与命名空间参考 `internal/configcenter/spec`
- 无审批流；写操作原因写入审计

## 启动

```bash
cd frontend
pnpm install
pnpm dev:config
```

默认端口 `5888`。登录页任意非空账号密码即可进入（mock）。

## 说明

- `accessMode: frontend`，菜单由 `src/router/routes/modules/config.ts` 定义
- API 在 `src/api/configcenter/`，不依赖后端进程
- 未改 CI Dockerfile / gates；需要进发布流水线时再登记
