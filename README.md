# ProxyGate · 一体化轻量级子域名反向代理管理平台

ProxyGate 把「子域名分配 + 反向代理 + HTTPS 证书自动申请/续期」做成**一个可执行文件**：
前端（Umi Max + Ant Design Pro）通过 `go:embed` 内嵌，反向代理与 ACME 由 **Caddy v2 以 Go 模块形式跑在同一进程内**，业务数据存放在本地 SQLite。

你只需要在域名服务商处配置**一次**泛域名解析：

```
*.a.domain.com  →  你的服务器公网 IP
```

此后所有子域名的分配、代理配置、证书签发与续期都在管理面板完成，**不需要改 DNS、不需要手写 Nginx 配置、不需要单独安装或维护 Caddy**。

---

## 一、核心特性

| 能力 | 说明 |
|---|---|
| 单文件交付 | 前端、后端、代理引擎、ACME 客户端全部在一个二进制内；运行时不需要 Node.js、Nginx、Caddy、MySQL、Redis |
| 动态生效 | 新增/修改/删除/启用/禁用代理后**无需重启进程**，配置以 Caddy JSON 形式热加载，失败自动保留上一次有效配置 |
| 子域名自动分配 | 按应用名称生成 / 随机生成 / 手动指定；自动转为合法 DNS 标签，`full_domain` 数据库唯一索引兜底并发冲突 |
| HTTPS 三种来源 | 独立域名自动申请（HTTP-01）、泛域名证书（DNS-01，内置腾讯云 DNSPod 模块）、手动导入证书 |
| 证书状态真实 | 证书状态来自**实际证书文件**（扫描 Caddy 证书存储）与 **Caddy 原生证书事件**（`cert_obtained` / `cert_failed`），不靠配置推断 |
| 安全设计 | 单个管理员、bcrypt 密码哈希、会话 Cookie、CSRF 同源校验、登录限速、DNS 密钥 AES-256-GCM 加密、云元数据地址拦截、代理循环检测；面板默认对外监听，可用安全组限制来源 |
| 可观测 | 仪表盘（全部为真实统计）、操作日志、引擎状态、证书到期提醒 |
| 部署友好 | 单二进制 / 单容器 / systemd 三种方式，支持 `linux/amd64` 与 `linux/arm64` |

### 明确不做的事

自建权威 DNS、DNS 记录管理、Docker 容器发现、应用部署编排、内网穿透、多租户、用户注册、CDN、集群、负载均衡、Kubernetes、计费、外部代理引擎管理。
系统也不提供 **Caddy Admin API 地址 / 外部 Caddy 服务 / Caddy Token / Docker Socket** 之类配置项 —— 代理引擎是内部实现细节，不是需要用户维护的外部依赖。

---

## 二、架构

```
┌───────────────────────── proxygate（单进程） ─────────────────────────┐
│                                                                      │
│  Gin HTTP Server (:8080)          Caddy v2 引擎（库内嵌，同一进程）    │
│  ├── /api/v1/**  管理 API         ├── :80  HTTP 代理 + ACME HTTP-01   │
│  └── /**         内嵌管理面板      ├── :443 HTTPS 代理（ACME/DNS-01）  │
│         (go:embed)                └── Admin API 已关闭（不监听 2019）  │
│                                                                      │
│  业务层：认证 / 基础域名 / 代理 / 证书 / DNS Provider / 设置 / 日志      │
│                     │                              │                  │
│              SQLite（GORM）                  文件存储                  │
│          data/database/proxygate.db     data/certificates（证书+ACME账户）│
│                                          data/secrets（加密主密钥）     │
└──────────────────────────────────────────────────────────────────────┘
```

关键设计：

- **SQLite 是期望配置的唯一事实来源**。每次变更 → 读取快照 → 编译为 Caddy JSON → 结构校验 → `caddy.Load()` 串行加载 → 回写每个代理的「配置应用状态」。
- **期望状态与实际状态分离**：`sync_status`（配置是否生效）、证书 `status`（是否签发）分别维护；加载失败时旧配置继续服务，面板展示真实错误。
- **不重复实现底层能力**：ACME 协议、证书续期、WebSocket/SSE 代理、HTTP/3 全部交给 Caddy；本项目只做「配置编译、状态管理、安全校验、界面」。

---

## 三、快速开始

### 3.1 从源码构建

依赖：Go 1.24+、Node.js 20+、pnpm。

```bash
git clone <repo> && cd proxygate

make build          # 构建前端 → 内嵌 → 编译当前平台单文件
sudo ./proxygate    # 默认 80/443/8080，需要绑定特权端口
```

交叉编译 Linux 双架构：

```bash
make build-all      # 产出 dist/proxygate-linux-amd64、dist/proxygate-linux-arm64
```

只改后端时可用 `make build-go`（跳过前端构建，要求 `internal/web/dist` 已存在）。

### 3.2 Docker（可选）

```bash
docker compose up -d --build
```

- 端口：`80`、`443`、`8080` 对外，其中 `8080` 是管理面板，可直接远程访问。
- 数据：`./data` 挂载到容器 `/data`。
- 非 root 运行，通过 `cap_add: NET_BIND_SERVICE` 获得绑定 80/443 的权限。

### 3.2.1 使用 CI 构建好的镜像（推荐）

仓库自带 GitHub Actions 流水线（`.github/workflows/docker.yml`），推送到 `main` 或打 `v*` tag 时自动构建
`linux/amd64` + `linux/arm64` 两个架构并推送到腾讯云 CCR：

```
ccr.ccs.tencentyun.com/nanxun111/proxy_gate
```

```bash
# 多架构 tag（amd64 + arm64，docker 会自动选架构）
docker pull ccr.ccs.tencentyun.com/nanxun111/proxy_gate:latest

# 若 registry 不支持 manifest list，直接用单架构 tag
docker pull ccr.ccs.tencentyun.com/nanxun111/proxy_gate:latest-amd64
docker pull ccr.ccs.tencentyun.com/nanxun111/proxy_gate:latest-arm64

docker run -d --name proxygate --restart unless-stopped \
  --cap-add NET_BIND_SERVICE \
  -p 80:80 -p 443:443 -p 8080:8080 \
  -v /opt/proxygate/data:/data \
  ccr.ccs.tencentyun.com/nanxun111/proxy_gate:latest
```

分支策略与构建触发：

| 分支/动作 | 是否触发镜像构建 |
|---|---|
| 推送到 `dev` | 否（日常开发都在这里） |
| 合并/推送到 `main` | 是，产出 `:latest` 与 `:sha-xxxxxxx` |
| 推送 `v*` tag | 是，产出同名 tag |
| Actions 页面手动 Run | 是 |

启用流水线前需要在仓库 **Settings → Secrets and variables → Actions** 中添加：

| Secret | 说明 |
|---|---|
| `CCR_USERNAME` | 腾讯云容器镜像服务登录用户名 |
| `CCR_PASSWORD` | CCR 访问凭证中的登录密码 |

添加后到 **Actions → docker → Run workflow** 手动触发一次即可。

### 3.3 systemd

```bash
sudo useradd -r -s /usr/sbin/nologin proxygate
sudo mkdir -p /var/lib/proxygate && sudo chown proxygate:proxygate /var/lib/proxygate
sudo install -m 0755 proxygate /usr/local/bin/proxygate
sudo install -m 0644 deploy/proxygate.service /etc/systemd/system/proxygate.service
sudo systemctl daemon-reload && sudo systemctl enable --now proxygate
journalctl -u proxygate -f
```

unit 文件已配置 `AmbientCapabilities=CAP_NET_BIND_SERVICE`、`ProtectSystem=strict`、`ReadWritePaths=/var/lib/proxygate`。

---

## 四、首次启动与初始化

1. 浏览 `http://<服务器IP>:8080`（本机则用 `http://127.0.0.1:8080`）。
2. 首次访问会跳转到**初始化页面**，创建管理员账号：
   - 账号 3–32 位，允许字母、数字、`_`、`-`、`.`；
   - 密码至少 10 位且同时包含字母和数字；
   - 密码以 bcrypt（cost 12）加盐哈希存储，**系统中不存在硬编码默认密码**。
3. 创建后自动登录，进入仪表盘。

> 忘记密码：停止服务后删除数据库中的 `users` 表记录（或删除整个 `data/database`）重新初始化。生产环境请先备份。

---

## 五、启动参数与环境变量

监听地址、管理端口、数据目录属于**启动级配置**，只能在启动时指定，不能在 Web 面板修改（避免误配置导致面板失联）。

| 参数 | 环境变量 | 默认值 | 说明 |
|---|---|---|---|
| `-data-dir` | `PROXYGATE_DATA_DIR` | `./data` | 持久化根目录 |
| `-http-addr` | `PROXYGATE_HTTP_ADDR` | `0.0.0.0:80` | HTTP 代理 + ACME HTTP-01 |
| `-https-addr` | `PROXYGATE_HTTPS_ADDR` | `0.0.0.0:443` | HTTPS 代理 |
| `-admin-addr` | `PROXYGATE_ADMIN_ADDR` | `0.0.0.0:8080` | 管理面板与 API，默认对外监听 |
| `-log-level` | `PROXYGATE_LOG_LEVEL` | `info` | `debug`/`info`/`warn`/`error` |
| `-master-key-file` | `PROXYGATE_MASTER_KEY_FILE` | `data/secrets/master.key` | 凭据加密主密钥文件 |
| — | `PROXYGATE_MASTER_KEY` | 空 | 直接提供 32 字节 base64/hex 主密钥（优先级最高） |
| `-acme-staging` | `PROXYGATE_ACME_STAGING` | `false` | 强制使用 ACME 测试环境（面板设置优先） |
| `-version` | — | — | 打印版本后退出 |

本地开发（不占用 80/443）：

```bash
make dev     # 面板 127.0.0.1:18080，代理 8081/8443
```

> 注意：`http_port`/`https_port` 会被 Caddy 用于 ACME 挑战端口，**非 80/443 时真实签发无法完成**，仪表盘会给出提示。

---

## 六、数据目录

```
data/
├── database/proxygate.db          # SQLite（WAL 模式，权限 0600）
├── certificates/                  # Caddy 文件存储根目录
│   ├── certificates/<issuer>/<域名>/<域名>.crt|.key   # 自动签发的证书
│   ├── acme/                      # ACME 账户密钥（丢失需重新注册账户）
│   ├── ocsp/                      # OCSP staple 缓存
│   └── manual/<id>.crt|.key       # 手动导入的证书（0600）
├── secrets/master.key             # AES-256-GCM 主密钥（0600，与密文分离保存）
├── config/startup.json            # 启动配置快照（不含密钥）
├── config/last-good-caddy.json    # 上一次成功加载的 Caddy 配置（启动回退用）
└── logs/caddy.log                 # 代理引擎日志（20MB 轮转，保留 .1/.2）
```

---

## 七、使用指南

### 7.1 腾讯云域名泛解析配置

以 `a.domain.com` 为例，登录腾讯云 DNSPod 控制台：

| 主机记录 | 记录类型 | 线路 | 记录值 | TTL |
|---|---|---|---|---|
| `*` | A | 默认 | 服务器公网 IP | 600 |
| `@` | A | 默认 | 服务器公网 IP | 600 |

- 第一行是泛解析，覆盖 `blog.a.domain.com`、`app.a.domain.com` 等所有一级子域；
- 第二行让 `a.domain.com` 本身也可访问（泛解析**不覆盖**主域名）；
- 如果基础域名是主域名（如 `example.com`），则填 `*` 与 `@`；
- DNS 生效后，在面板「基础域名」页点击「检测」，系统会用一个随机测试子域验证（受递归 DNS 缓存影响，仅作辅助判断）。

### 7.2 添加基础域名

「基础域名」→「新增基础域名」：

- 域名：`a.domain.com`（不要填 `*`、不要带 `http://` 或端口）
- 默认 HTTPS 策略：自动申请 / 泛域名证书 / 仅 HTTP
- 可设为默认域名，新增代理时自动选中

### 7.3 新增反向代理

假设本机有一个监听 `8080` 的应用（IP `192.168.1.10`）：

| 字段 | 填写 |
|---|---|
| 应用名称 | `blog` |
| 基础域名 | `a.domain.com` |
| 子域名分配方式 | 按应用名称自动生成 |
| 目标协议 | HTTP |
| 目标 IP / 主机名 | `192.168.1.10` |
| 目标端口 | `8080` |
| HTTPS 策略 | 自动申请独立证书 |
| 启用 | 是 |

保存后系统生成：

```
https://blog.a.domain.com  →  http://192.168.1.10:8080
```

访问 `https://blog.a.domain.com` 即可。证书由 Caddy 在后台通过 HTTP-01 自动申请，状态在「证书管理」中实时更新（等待申请 → 正在申请 → 已签发）。

**注意事项**

- 目标地址会做严格校验：禁止云元数据地址（`169.254.169.254`、`100.100.100.200` 等），禁止指向系统自身监听端口或其他已注册域名（防代理循环），内网地址默认允许（可在设置中关闭）。
- 高级设置（默认折叠）支持：HTTP→HTTPS 跳转、自定义 Host 头、自定义请求/响应头、连接与响应头超时、跳过上游 TLS 校验（默认关闭）。
- WebSocket、SSE、流式响应、大文件上传开箱即用（`flush_interval = -1`）。

### 7.3.1 把站点绑到根域（`r.nxsir.cn` 本身）

泛解析 `*.r.nxsir.cn` **只在左侧有一层标签时匹配**，因此不覆盖 `r.nxsir.cn`。要绑根域：

1. 「代理管理」→ 新增代理 → 子域名分配方式选「手动指定」→ 子域名填 `@`；
2. 系统会把完整域名落成 `r.nxsir.cn`（而不是 `@.r.nxsir.cn`）；
3. DNS 侧为根域单独加记录（`@` 的 A/AAAA，或 CNAME 到某处）；
4. **证书要单独处理**：泛域名证书不覆盖根域，需要为 `r.nxsir.cn` 单独申请一张「独立域名证书」
   （无公网 IP 时用「手动添加 TXT 记录」，TXT 名是 `_acme-challenge.r.nxsir.cn`，只有一个值）。

HTTPS 策略建议选「自动申请独立证书」或「手动导入证书」；不要选「使用泛域名证书」——系统会检测到不覆盖并回落到自动申请，列表里能看到「实际生效」策略。

### 7.3.1 把站点绑到根域（`r.nxsir.cn` 本身）

泛解析 `*.r.nxsir.cn` **只在左侧有一层标签时匹配**，因此不覆盖 `r.nxsir.cn`。要绑根域：

1. 「代理管理」→ 新增代理 → 子域名分配方式选「手动指定」→ 子域名填 `@`；
2. 系统会把完整域名落成 `r.nxsir.cn`（而不是 `@.r.nxsir.cn`）；
3. DNS 侧为根域单独加记录（`@` 的 A/AAAA，或 CNAME 到某处）；
4. **证书要单独处理**：泛域名证书不覆盖根域，需要为 `r.nxsir.cn` 单独申请一张「独立域名证书」
   （无公网 IP 时用「手动添加 TXT 记录」，TXT 名是 `_acme-challenge.r.nxsir.cn`，只有一个值）。

HTTPS 策略建议选「自动申请独立证书」或「手动导入证书」；不要选「使用泛域名证书」——系统会检测到不覆盖并回落到自动申请，列表里能看到「实际生效」策略。

### 7.4 独立域名证书（HTTP-01）

前置条件：域名 A 记录指向本机、公网 **80** 端口可达。

1. 先在「代理管理」创建该域名的代理，HTTPS 策略选「自动申请独立证书」；
2. 「证书管理」→「申请证书」→ 类型选「独立域名证书」→ 选择代理域名 → 提交；
3. 状态会经历 `等待申请 → 正在申请 → 已签发`；失败时显示真实原因（例如 `HTTP-01 challenge failed: ...`）。

无需任何 DNS API 密钥。若失败，先检查：DNS 是否已生效、80 端口是否被安全组/防火墙拦截、是否有其他程序占用 80。

### 7.5 泛域名证书（腾讯云 DNS-01）

泛域名**只能用 DNS-01**（ACME 协议限制，通配符不支持 HTTP-01），需要 DNS API 凭据。

**第一步：创建腾讯云子账号密钥（最小权限）**

1. 腾讯云控制台 → 访问管理 CAM → 用户 → 新建子用户（仅编程访问）；
2. 授予 `QcloudDNSPodFullAccess`（或自定义策略仅允许 DNSPod 的解析读写）；
3. 记录 `SecretId` 与 `SecretKey`。

**第二步：在面板配置 Provider**

「系统设置」→「DNS Provider」→「添加 Provider」：填写名称、SecretId、SecretKey → 保存 → 点「检测」。
检测会用只读接口读取默认基础域名的解析记录，成功即可用。凭据以 AES-256-GCM 加密存储，主密钥在 `data/secrets/master.key`，接口只返回脱敏后的 SecretId。

**第三步：申请泛域名证书**

「证书管理」→「申请证书」→ 类型选「泛域名证书」→ 选择基础域名与 DNS Provider → 提交。
Caddy 会通过 DNS-01 验证（自动创建 `_acme-challenge` TXT 记录，验证后清理），签发 `*.a.domain.com`。

**第四步：让代理使用泛域名证书**

把代理的 HTTPS 策略改为「使用泛域名证书」（或把基础域名的默认策略设为泛域名）。多个代理共用同一张证书，Caddy 会优先复用覆盖该子域的通配符证书，不会为每个子域单独签发。

**服务器没有公网 IP 也能签**

DNS-01 只要求"服务器能出网访问 CA"，CA 从不回连你的服务器。因此：

- 解析指向内网 IP（`192.168.x.x` / `10.x.x.x`）完全不影响签发；
- 不需要 80/443 端口映射、不需要公网 IP、不需要内网穿透；
- 唯一前提：客户端（浏览器）能把这个域名解析到那台内网机器（内网 DNS 或 hosts），否则是"连不上"，与证书无关。

**没有 DNS API 密钥时：手动添加 TXT 记录**

申请证书时把「验证方式」选为「手动添加 TXT 记录」：

1. 提交后系统会创建 ACME 订单，并在证书列表显示需要添加的 TXT 记录（名称形如 `_acme-challenge.*.a.domain.com`，值是一串随机哈希）；
2. 在域名服务商控制台按提示添加该 TXT 记录（TTL 默认即可）；
3. 回到面板点该证书的「验证」→「我已添加，开始验证」，CA 会立即校验；
4. 校验通过后证书自动下载、落盘并热加载，状态变为「已签发」；那条 TXT 记录可以删除。

限制与续期：

- 证书有效期 90 天，手动方式**不会自动续期**。到期前在证书列表点「续期」，会重新走一次“给出 TXT → 你添加 → 点验证”的流程；
- **续期期间旧证书继续对外服务**：只有新证书签发成功后才替换文件并热加载；续期失败会回滚状态并保留错误信息，正在使用的 HTTPS 不会中断；
- 等待上限 30 分钟，超时后状态变为「申请失败」，可点「重试」重新发起；
- 新增应用时把 HTTPS 策略设为「使用泛域名证书」，即可复用这张证书，不需要再申请、也不会再要求添加 TXT。

**必须知道的限制**

- `*.a.domain.com` 覆盖 `blog.a.domain.com`，但**不覆盖** `a.domain.com` 本身，也**不覆盖** `x.y.a.domain.com`；
- 只配置 DNS Provider 不会自动创建任何业务解析记录 —— 解析仍由你在域名商处管理；
- 若泛域名证书尚未签发就被代理引用，系统会回落到「自动申请独立证书」并在界面标注实际生效策略。

### 7.6 手动导入证书

「证书管理」→「导入证书」：粘贴 PEM 证书链（站点证书在前、中间证书在后）与 PEM 私钥。

导入时自动校验：证书格式、私钥格式（PKCS#1/PKCS#8/EC）、证书与私钥是否匹配、有效期、域名覆盖范围（SAN）、证书链签名关系。
手动证书**不自动续期**，系统会在到期前按提醒天数告警；支持「替换」更新内容（替换后必须仍覆盖所有引用它的域名），存在关联代理时禁止删除。

---

## 八、防火墙与端口

| 端口 | 协议 | 用途 | 是否对公网开放 |
|---|---|---|---|
| 80 | TCP | HTTP 代理、ACME HTTP-01、HTTP→HTTPS 跳转 | 是（证书签发必需） |
| 443 | TCP | HTTPS 代理 | 是 |
| 443 | UDP | HTTP/3（QUIC，可选） | 可选 |
| 8080 | TCP | 管理面板与 API | 是（**务必限制来源 IP**，见第九节） |
| 2019 | TCP | Caddy Admin API | **从不开放**（已禁用） |

```bash
# firewalld
sudo firewall-cmd --permanent --add-service=http --add-service=https
sudo firewall-cmd --reload
# ufw
sudo ufw allow 80,443/tcp
```

云服务器还需在安全组放行 80/443；**不要**放行 8080。

---

## 九、管理面板安全访问

默认监听 `0.0.0.0:8080`，装到服务器后直接访问 `http://<服务器IP>:8080` 即可，无需额外配置。

面板走的是明文 HTTP，因此**至少要做一件事**（三选一）：

1. **限制来源 IP（推荐，最省事）**：云安全组 / 防火墙只放行你自己的出口 IP。
   ```bash
   # ufw 示例：只允许固定 IP 访问面板
   sudo ufw allow from 203.0.113.10 to any port 8080 proto tcp
   # firewalld 示例
   sudo firewall-cmd --permanent --add-rich-rule='rule family="ipv4" source address="203.0.113.10" port port="8080" protocol="tcp" accept'
   ```
2. **前置 HTTPS 反向代理**：用 Nginx/Caddy 给它一个域名 + 证书，只暴露 443。
3. **收回本机监听**：改成 `-admin-addr 127.0.0.1:8080`，用 SSH 隧道访问：
   ```bash
   ssh -L 8080:127.0.0.1:8080 user@your-server
   ```

系统启动时如果检测到面板对外监听，会在日志中给出一次提醒（只提醒，不阻止）。

登录本身已有防护：bcrypt 加盐哈希、登录限速（5 次/15 分钟后指数退避）、会话 Cookie `HttpOnly` + `SameSite=Lax`。但明文链路会暴露传输内容，**能上 HTTPS 就上 HTTPS**。

面板与公网代理入口在物理上分离：管理 API 只跑在独立监听端口上，不会被任何 `*.a.domain.com` 路由命中。

---

## 十、数据备份与恢复

需要备份的只有 `data/` 目录（数据库 + 证书 + 主密钥）。

```bash
# 推荐：停服后冷备（保证 SQLite WAL 一致性）
sudo systemctl stop proxygate
sudo tar czf proxygate-data-$(date +%F).tar.gz -C /var/lib proxygate
sudo systemctl start proxygate
```

在线备份（使用 SQLite 自带备份，避免 WAL 半写）：

```bash
sqlite3 /var/lib/proxygate/database/proxygate.db ".backup '/backup/proxygate-$(date +%F).db'"
tar czf /backup/certs-$(date +%F).tar.gz -C /var/lib/proxygate certificates secrets
```

恢复：

```bash
sudo systemctl stop proxygate
sudo rm -rf /var/lib/proxygate && sudo mkdir -p /var/lib/proxygate
sudo tar xzf proxygate-data-2026-01-01.tar.gz -C /var/lib
sudo chown -R proxygate:proxygate /var/lib/proxygate
sudo systemctl start proxygate
```

> 一定要连同 `data/secrets/master.key` 与 `data/certificates/acme/` 一起备份：
> 前者丢失会导致 DNS 凭据无法解密，后者丢失会重新注册 ACME 账户并可能触发签发频率限制。

---

## 十一、升级与数据库迁移

1. 备份 `data/`（见上节）；
2. 替换二进制文件（或 `docker compose up -d --build`）；
3. 重启服务。启动时自动执行 GORM `AutoMigrate`，并在 `schema_versions` 表记录结构版本；
4. 打开面板核对「系统设置 → 系统状态」：引擎运行中、配置版本增加、证书数量正常。

回滚：换回旧二进制并恢复备份的数据目录。数据库迁移只做增量（新增表/列），不会删除既有数据。

---

## 十二、代码结构

```
cmd/proxygate/            入口：启动参数、依赖装配、后台任务、优雅关闭
internal/config/          启动级配置与目录/主密钥
internal/storage/         GORM 模型、连接、自动迁移
internal/auth/            初始化/登录/会话/改密、限速
internal/domain/          基础域名、DNS 检测、子域名规则（slug/随机/校验）
internal/proxy/           代理 CRUD、目标校验（SSRF/循环）、健康检查
internal/engine/          Caddy 生命周期、DB→JSON 编译、结构校验、证书事件模块、DNS 模块
internal/certificate/     证书元数据、PEM 解析校验、存储扫描对账、状态机
internal/dnsprovider/     凭据 AES-GCM 加解密、CRUD、连通性检测
internal/settings/        系统设置（带校验与默认值）
internal/oplog/           操作日志（异步批量写入 + 保留期清理）
internal/api/             Gin 路由、统一响应/错误码、中间件、OpenAPI
internal/web/             go:embed 前端产物 + SPA 回退
web/                      Umi Max + Ant Design Pro 前端工程
scripts/smoke.sh          端到端验收脚本（33 项）
scripts/build.sh          一键构建
deploy/proxygate.service  systemd unit
docs/openapi.yaml         OpenAPI 3 描述（运行时也从 /api/v1/openapi.yaml 提供）
```

---

## 十三、安全设计要点

- **认证**：单管理员，bcrypt cost 12；会话为 32 字节随机 token，数据库只存 SHA-256 摘要；Cookie `HttpOnly` + `SameSite=Lax`（HTTPS 下自动 `Secure`）；7 天滑动过期；改密后吊销其他会话。
- **限速**：登录按「账号 + IP」5 次/15 分钟，超限指数退避；证书重试有最小间隔，避免触发 CA 频率限制。
- **CSRF**：变更请求必须携带 `X-Requested-With: ProxyGate` 且 `Origin`/`Referer` 与 Host 同源。
- **SQL 注入**：全部使用参数化查询（GORM）。
- **XSS**：React 默认转义；不渲染后端返回的 HTML。
- **SSRF / 元数据保护**：目标地址解析后逐个校验，默认拦截 `169.254.0.0/16`、`100.100.100.200`、`fd00:ec2::254`、组播/广播/未指定地址；可在设置中追加自定义 CIDR。保存与每次配置加载前都会重新解析校验（缓解 DNS 重绑定）。
- **代理循环**：禁止目标指向本进程监听端口、自身域名或已注册域名。
- **未注册域名**：HTTP 侧兜底 404；HTTPS 侧没有匹配证书则握手失败；**不启用 on-demand TLS**，未知域名永远不会触发证书申请。
- **密钥保护**：DNS 凭据加密存储，主密钥独立文件（0600）；证书私钥 0600；接口与日志均不返回/记录私钥、密码或密钥。
- **引擎隔离**：Caddy Admin API 关闭（不监听 2019），配置只能由业务层通过 `caddy.Load` 变更。

---

## 十四、验收与测试

```bash
# 单元测试（子域名规则、PEM 校验、目标校验、配置编译、API 响应）
make test
make vet

# 端到端验收（需先启动开发实例）
make dev            # 终端 A
make smoke          # 终端 B：33 项检查
```

`scripts/smoke.sh` 覆盖：初始化与登录、会话、改密校验、基础域名重复、自动子域名、反代转发、未知域 404、
禁用即断流、域名唯一性、云元数据拦截、代理循环拦截、保留子域名、手动证书导入、泛域名证书多子域复用、
HTTP→HTTPS 308、未注册 HTTPS 域 404、仪表盘统计、引擎状态、日志记录、私钥/密钥不外泄。

真实 ACME 签发需要公网 80/443 与已生效的解析；本地可用「ACME 测试环境（staging）」开关或自签证书验证全链路。

---

## 十五、常见问题

**Q1：申请证书一直失败，提示 HTTP-01 challenge failed？**
检查：域名是否解析到本机（`dig +short blog.a.domain.com`）、公网 80 是否可达（安全组/防火墙）、80 是否被其他程序占用、是否误开了 staging 开关。

**Q2：泛域名证书申请失败？**
泛域名必须 DNS-01：确认已配置 DNS Provider 且「检测」通过、子账号拥有 DNSPod 解析权限、域名确实托管在 DNSPod。错误详情会显示在证书列表的提示中。

**Q2.5：服务器没有公网 IP / 域名解析到内网地址，还能签证书吗？**

能。DNS-01 只校验 DNS 里的 TXT 记录，CA 不会访问你的服务器。用「自动（DNS Provider）」或「手动添加 TXT 记录」都可以签发公网信任的证书。HTTP-01 才要求 80 端口对外可达。

**Q3：为什么 `https://a.domain.com` 打不开，但 `https://blog.a.domain.com` 正常？**
`*.a.domain.com` 不覆盖 `a.domain.com`，需要单独为它创建代理（子域名填一个额外前缀，或单独配置 `@` 记录并申请独立证书）。

**Q4：改了代理配置，多久生效？**
立即生效（同步热加载，通常几十毫秒）。面板「配置状态」显示「已生效」即完成；失败时显示错误且保留上一次有效配置。

**Q5：浏览器提示证书不受信任？**
说明当前用的是 ACME 测试环境（staging）或自签证书。生产环境请关闭 staging 并重新申请。

**Q6：面板打不开？**
检查安全组/防火墙是否放行 8080 端口、`PROXYGATE_ADMIN_ADDR` 是否被环境变量覆盖、以及服务是否已正常启动（`systemctl status proxygate` / `docker logs proxygate`）。

**Q7：能不能代理 WebSocket / SSE / gRPC？**
WebSocket、SSE、流式响应开箱即用。gRPC 需要 HTTP/2 上游，本项目未针对 h2c 做专门配置，如需使用建议在 Caddyfile 模式下定制。

**Q8：数据能不能迁移到另一台机器？**
可以：拷贝整个 `data/` 目录（含 `secrets/` 与 `certificates/`）到新机器，修改解析指向新 IP，重启即可。证书可继续使用，续期由 Caddy 自动完成。

---

## 十六、已知限制

- Caddy 的 `events` 机制在 v2.x 标记为 EXPERIMENTAL，因此除事件驱动外，系统每 30 秒还会扫描证书存储做**真相对账**（续期后序列号变化、重启后恢复）。
- 当前 DNS Provider 只内置腾讯云 DNSPod（`internal/engine/dnsmodule.go` 中封装 `libdns/tencentcloud`）。新增 Cloudflare / 阿里云只需在同一文件追加同构模块并注册新的 `dns.providers.*` 模块名，再在设置页加入选项。
- 本地开发端口非 80/443 时无法完成真实 ACME 签发（Caddy 会把 `http_port` 用作挑战端口）。
- 未实现多用户与细粒度权限、DNS 记录管理、容器发现、集群（见「明确不做的事」）。

---

## 许可

MIT
