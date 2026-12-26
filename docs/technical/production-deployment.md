# 生产部署与验收

本文档描述使用 Nginx、HTTPS/WSS 和 systemd 部署 Remote Claude Code Hub 的基线方案。示例域名 `hub.example.com` 必须替换为真实域名，示例路径和账号可按环境调整。真实 Token、Basic Auth 密码、Claude 凭据和证书私钥不得写入仓库。

## 1. 安全边界与前提

部署前必须确认：

- 一个域名已解析到 Control Plane 服务器的公网地址，并开放 80/443；服务器具备 sudo 权限。
- Control Plane 只监听 `127.0.0.1:8080`，防火墙不得向公网开放 8080。
- 当前 `/api/v1/*` 没有应用层用户鉴权。Nginx 模板默认使用 Basic Auth 作为共享外围保护；也可改为 VPN 或 IP 白名单，但不能直接暴露无保护的 API。
- Browser Token 只保护 Terminal/Chat WebSocket attach，不代替 API 鉴权。Basic Auth 与 Browser Token 是不同凭证。
- Agent Token 是 Control Plane 与所有 Runtime Agent 共享的 Bearer Token。`/ws/agent` 不使用 Basic Auth，仍由 Control Plane 校验 Agent Token。
- Runtime Agent 使用独立的现有 Linux 用户运行，该用户已完成 Claude Code 登录，并只拥有必要 Workspace 的访问权限。
- 公网只允许 HTTPS/WSS。不要使用 `curl -k`，不要设置 `control_plane.allow_insecure: true`。

典型链路：

```text
Browser ── HTTPS/WSS ──> Nginx ── HTTP/WS ──> 127.0.0.1:8080 Control Plane
Runtime Agent ── WSS /ws/agent + Bearer Token ──> Nginx ──> Control Plane
```

## 2. 部署文件

| 文件 | 用途 |
| --- | --- |
| `deploy/config/control-plane.yaml` | Control Plane 生产配置基线 |
| `deploy/config/runtime-agent.yaml` | Runtime Agent 生产配置基线 |
| `deploy/nginx/remote-claude-hub.conf` | SPA、API、HTTPS/WSS 和缓存配置 |
| `deploy/systemd/remote-claude-control-plane.service` | Control Plane 服务与沙箱 |
| `deploy/systemd/remote-claude-agent.service` | Agent 服务模板与 tmux 保留设置 |
| `deploy/scripts/manage-token.sh` | 生成或轮换随机 Token |
| `deploy/scripts/install-agent.sh` | 安装或升级 Agent |
| `deploy/scripts/uninstall-agent.sh` | 卸载 Agent，默认保留数据 |
| `deploy/scripts/backup-sqlite.sh` | WAL 安全的 SQLite 在线备份 |
| `deploy/scripts/restore-sqlite.sh` | 停服恢复及失败回滚 |
| `deploy/scripts/verify-deployment.sh` | 静态、备份和在线检查 |

## 3. 构建发布物

在 Linux 构建机或目标架构的构建环境中执行：

```sh
npm --prefix frontend ci
npm --prefix frontend run build

go -C control-plane build -trimpath -o ../control-plane-linux ./cmd/server
go -C runtime-agent build -trimpath -o ../runtime-agent-linux ./cmd/agent
```

跨架构构建时使用正确的 `GOOS`/`GOARCH`，并确认 SQLite 依赖支持目标平台。发布目录至少包含：

```text
control-plane-linux
runtime-agent-linux
frontend/dist/
deploy/
```

## 4. 安装 Control Plane

以下命令在 Control Plane 服务器执行。先安装 Token 生成所需的 OpenSSL：

```sh
sudo apt-get update
sudo apt-get install -y openssl

sudo useradd --system --user-group \
  --home-dir /var/lib/remote-claude-control-plane \
  --shell /usr/sbin/nologin remote-claude

sudo install -d -o root -g remote-claude -m 0750 /etc/remote-claude-control-plane
sudo install -d -o remote-claude -g remote-claude -m 0700 /var/lib/remote-claude-control-plane
sudo install -o root -g root -m 0755 control-plane-linux /usr/local/bin/remote-claude-control-plane
sudo install -o root -g remote-claude -m 0640 deploy/config/control-plane.yaml \
  /etc/remote-claude-control-plane/config.yaml

sudo bash deploy/scripts/manage-token.sh generate \
  --file /etc/remote-claude-control-plane/agent.token --group remote-claude
sudo bash deploy/scripts/manage-token.sh generate \
  --file /etc/remote-claude-control-plane/browser.token --group remote-claude

sudo install -o root -g root -m 0644 \
  deploy/systemd/remote-claude-control-plane.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now remote-claude-control-plane.service
curl --fail http://127.0.0.1:8080/api/v1/health
```

升级二进制后执行 `sudo systemctl restart remote-claude-control-plane.service`。配置和 Token 文件也只在启动时加载，修改后需要重启。

## 5. 安装前端、Nginx 与证书

安装系统包并发布静态文件：

```sh
sudo apt-get install nginx apache2-utils certbot python3 rsync
sudo install -d -o root -g root -m 0755 /srv/remote-claude-hub/frontend
sudo rsync -a --delete frontend/dist/ /srv/remote-claude-hub/frontend/
sudo install -d -o root -g root -m 0755 /var/www/certbot
```

创建共享 Basic Auth 用户；密码只在交互提示中输入：

```sh
sudo htpasswd -c -B /etc/nginx/remote-claude-hub.htpasswd admin
sudo chown root:www-data /etc/nginx/remote-claude-hub.htpasswd
sudo chmod 0640 /etc/nginx/remote-claude-hub.htpasswd
```

### 5.1 先申请证书

完整 Nginx 配置引用证书文件，因此先创建临时 HTTP 站点：

```nginx
server {
    listen 80;
    listen [::]:80;
    server_name hub.example.com;

    location ^~ /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }
}
```

将其写入 `/etc/nginx/conf.d/remote-claude-bootstrap.conf`，替换真实域名后执行：

```sh
sudo nginx -t
sudo systemctl reload nginx
sudo certbot certonly --webroot -w /var/www/certbot -d hub.example.com
```

### 5.2 启用完整站点

1. 将 `deploy/nginx/remote-claude-hub.conf` 复制到 `/etc/nginx/conf.d/remote-claude-hub.conf`。
2. 把所有 `hub.example.com` 替换为真实域名；如使用不同前端目录或证书路径，同时修改。
3. 删除临时 `remote-claude-bootstrap.conf`。
4. 执行：

```sh
sudo nginx -t
sudo systemctl reload nginx
```

完整配置保留 ACME webroot，后续可使用 `sudo certbot renew --dry-run` 验证续期。HSTS 已启用；若不应覆盖子域名，移除 `includeSubDomains` 后再启用。

## 6. 安装 Runtime Agent

在每台 Runtime Host 执行：

1. 使用 `deploy/install-runtime-tools.sh` 准备 Go、tmux、stty、Git 和 Claude Code。
2. 以 Runtime 用户完成 `claude` 登录，确认 `claude --version` 和 `tmux -V`。
3. 创建允许的 Workspace 根目录，例如 `/srv/claude-projects`，并确保只有 Runtime 用户及必要管理员可写。
4. 复制 `deploy/config/runtime-agent.yaml`，修改唯一的 `agent.id`、名称、真实 WSS 域名和 Workspace allowlist。
5. 通过安全文件传输将 Control Plane 的 `agent.token` 复制到该主机临时文件。不要通过聊天、Shell 参数或日志传递 Token 内容。

安装或升级：

```sh
sudo bash deploy/scripts/install-agent.sh \
  --binary /absolute/path/runtime-agent-linux \
  --config /absolute/path/runtime-agent.yaml \
  --token-file /absolute/path/agent.token \
  --user claude-runtime
```

脚本默认保留已有配置和 Token。可先使用 `--no-start`，检查 `/etc/systemd/system/remote-claude-agent.service` 后再启动：

```sh
sudo systemctl start remote-claude-agent.service
systemctl status remote-claude-agent.service
journalctl -u remote-claude-agent.service -n 100 --no-pager
```

Agent unit 固定 `TMUX_TMPDIR=/var/lib/remote-claude-agent/tmux` 并使用 `KillMode=process`，避免 Agent 重启时由 systemd 杀掉持久化 tmux。不要把这些设置改成用户级共享 tmux socket。

## 7. Token 轮换

### Browser Token

```sh
sudo bash deploy/scripts/manage-token.sh rotate \
  --file /etc/remote-claude-control-plane/browser.token --group remote-claude
sudo systemctl restart remote-claude-control-plane.service
```

所有浏览器需要使用新 Token 重新 attach。轮换不会修改 Agent Token。

### Agent Token

Agent Token 为全局共享凭证，必须安排维护窗口：

1. 在所有 Agent 和 Control Plane 上准备同一新 Token 文件。
2. 重启 Control Plane，使其加载新 Token。
3. 尽快重启所有 Agent，使其重新连接。
4. 检查 Host 全部恢复 Online，再结束维护窗口。

Basic Auth 密码使用 `htpasswd -B` 单独轮换，不写入 Token 文件。

## 8. SQLite 备份与恢复

两个服务均使用 WAL。不要直接复制正在写入的 `.db`、`.db-wal` 或 `.db-shm`。

在线备份：

```sh
sudo install -d -o root -g root -m 0700 /var/backups/remote-claude-hub
sudo bash deploy/scripts/backup-sqlite.sh \
  --db /var/lib/remote-claude-control-plane/control-plane.db \
  --output-dir /var/backups/remote-claude-hub
```

脚本通过 SQLite backup API 创建一致性快照，并验证 `integrity_check` 和 `foreign_key_check`。备份权限为 0600。定期把备份复制到独立故障域，并限制保留周期。

恢复 Control Plane：

```sh
sudo bash deploy/scripts/restore-sqlite.sh \
  --db /var/lib/remote-claude-control-plane/control-plane.db \
  --backup /var/backups/remote-claude-hub/BACKUP_FILE.sqlite3 \
  --service-unit remote-claude-control-plane.service \
  --yes
```

恢复会停止服务，保留旧 DB/WAL/SHM 的回滚目录；失败时尝试恢复旧库。验证完成前不要删除回滚目录。

恢复 Agent 前必须先结束该 Agent 的 Hub Session 和隔离 tmux Session。SQLite 快照不包含远端进程、tmux、工作目录或 Claude 历史，直接恢复活动系统可能造成状态分叉。

## 9. 验证与上线验收

静态和并发 WAL 备份测试：

```sh
bash deploy/scripts/verify-deployment.sh static
bash deploy/scripts/verify-deployment.sh self-test
```

在线检查使用 netrc 文件传递 Basic Auth，避免密码出现在命令行：

```text
machine hub.example.com login admin password YOUR_BASIC_AUTH_PASSWORD
```

将文件权限设为 0600，然后执行：

```sh
bash deploy/scripts/verify-deployment.sh live \
  --url https://hub.example.com --netrc-file /absolute/path/netrc
```

高端口隔离演练可额外指定 `--http-url http://localhost:18080`；使用标准 80/443 的生产环境无需该参数。

上线前还必须通过真实 UI/协议完成：

- 未认证请求被外围鉴权拒绝，证书链和 HTTP→HTTPS 正常。
- Agent 自动注册为 Online，错误 Agent Token 无法连接。
- Workspace allowlist 外路径被拒绝。
- 创建 Terminal/Chat Session，验证 attach、输入、resize、ChatEvent 重放、Stop generating 和斜杠命令。
- WebSocket 空闲超过 60 秒仍可继续交互，断线后可恢复。
- Agent 重启后 tmux Pane/进程保持，Terminal 可 Reconnect；Control Plane 重启后 Agent 自动重连。
- 停止、恢复、删除 Session 和离线 Host 删除均符合远端副作用边界。
- SQLite 备份已在隔离环境完成恢复演练，而不是只在生产库上验证备份文件。

## 10. 卸载 Agent

默认卸载仅移除 unit 和二进制，保留配置、数据库、日志、tmux、Workspace 和 Claude 历史：

```sh
sudo bash deploy/scripts/uninstall-agent.sh
```

`--purge` 还会删除 Agent 自有配置、数据和日志目录；如果无法确认专用 tmux socket 已没有 Session，脚本会拒绝执行。它不会删除用户、用户组、Workspace 或 Claude 历史。

## 11. 后续安全阶段

共享 Basic Auth、共享 Agent Token 和单 Browser Token 是当前 V1 部署边界，不是完整多用户授权。用户身份、Session 所有权、独立凭证生命周期和细粒度权限仍需后续实现。
