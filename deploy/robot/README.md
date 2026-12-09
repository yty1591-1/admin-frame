# 机器人安装静态入口

| 文件 | 说明 |
|---|---|
| `install.sh` | Stage-0：仅下载并 `exec` `ros-gateway-bootstrap` |

发布时将该目录下的 `install.sh` 映射到公开路径 `…/robot/install.sh`（CDN 或静态站），供：

```bash
curl -fsSL https://<platform-public>/robot/install.sh | sudo bash -s -- …
```

完整参数、制品约定与联调见 [docs/guides/robot-stage0-install.md](../../docs/guides/robot-stage0-install.md)。
