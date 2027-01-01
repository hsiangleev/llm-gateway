# LLM Gateway

[![CI and Docker release](https://github.com/hsiangleev/llm-gateway/actions/workflows/docker-publish.yml/badge.svg)](https://github.com/hsiangleev/llm-gateway/actions/workflows/docker-publish.yml)
[![Docker Hub](https://img.shields.io/badge/docker%20hub-hsiangleev%2Fllm--gateway-2496ED?logo=docker&logoColor=white)](https://hub.docker.com/r/hsiangleev/llm-gateway)

一个面向个人使用的轻量 LLM API 网关：只做常用的事，把多个 OpenAI 兼容上游收进一个地址和一个简单的管理后台。

本项目按“单人使用”设计，不包含多用户、分组、额度、充值或计费体系。

## 界面预览

登录页和总览页（演示数据）：

![登录页](docs/screenshots/login.png)

![总览页](docs/screenshots/dashboard.png)

## 已实现功能

对外接口：

| 接口 | 说明 |
| --- | --- |
| `GET /v1/models` | 返回后台启用且上游可用的模型别名，以及 `capabilities` 扩展字段 |
| `POST /v1/chat/completions` | OpenAI 兼容对话接口，支持流式 SSE 和非流式 |
| `POST /v1/images/generations` | OpenAI 兼容 JSON 生图接口 |
| `POST /v1/images/edits` | OpenAI 兼容图片编辑接口，`multipart/form-data` |

管理后台：

- API Key：创建、启用/禁用、编辑名称、删除，随时查看并复制完整 Key。
- 总览快捷入口：显示当前访问的 API 地址；配置内网 API 地址后可分别显示并复制，方便局域网直接调用 `/v1`。
- 上游：名称、Base URL、API Key、启用状态、流式用量开关。
- 模型路由：一个对外模型名可以按接口类型绑定多个上游，按优先级配置；上游模型名支持从上游获取可筛选的候选列表，也始终允许手动输入，获取不到列表时不显示下拉、不影响创建。
- 对话测试：内置类似网页版聊天页的测试界面，支持 SSE 流式输出、Markdown 与代码块、思考过程（`reasoning_content`）折叠、多轮上下文、停止/重新生成、Token 与缓存用量显示；可选择 API Key 与对话模型，支持系统提示词和 temperature。请求走 `/v1/chat/completions` 并记录到请求日志；历史对话只保存在浏览器 `localStorage`，不会上传到服务端，侧边栏历史在手机端以抽屉形式展开。
- 生图测试：对话测试页顶部的「生图」标签调用 `/v1/images/generations` 测试生图路由，支持输入提示词、停止生成与显示耗时/用量。`b64_json` 直接以 `data:` 内嵌显示；`url` 通过管理员图片代理 `GET /api/playground/image?url=...` 拉取（需要登录会话、仅允许公网 http/https 主机、拒绝内网/保留地址、限制 20 MiB、仅放行 PNG/JPEG/WebP/GIF/AVIF、响应带 `sandbox` CSP，不转发 Cookie 也不保存图片）。图片结果仅保留在当前页面内存，刷新后清空。
- 请求记录：按 Key、模型、接口、状态、时间筛选；查看每次上游尝试；流式对话请求额外记录首 Token 延迟（从网关开始处理到收到首个非空生成内容，忽略仅角色/用量分片），在请求详情中展示；每条请求按当前模型参考价和分时规则计算估算费用（参考价估算，非账单）。
- 历史用量导入：设置页可上传 `usage-badge` 导出的 `.zip`（`index.json` + 按月 `.ndjson.zst` 分片，校验分片 sha256 与行数）；解析后按「日期 + 小时 + 模型」保存聚合用量，只合并进总览统计、用量趋势、模型排行和年度活跃度，不写入请求记录，不参与按 API Key 排行，模型跨 provider 合并；导入时保存每天的行数归属，同一日期重复或重叠导入会按天覆盖旧的导入数据，不会重复累计，可删除导入批次；不保存压缩包和原始路径。
- 模型价格与费用估算：侧边栏「模型价格」页展示同步状态、模型价目表（支持搜索和分页）并可手动同步；后台默认从 `models.dev` 自动同步参考价（启动时和定时刷新，失败保留上次成功快照并显示错误），无需手动维护价格表。汇率自动从 `frankfurter.app`（ECB 参考汇率）获取并保留上次成功值；界面费用默认按人民币换算显示，右上角可随时切换美元，选择保存在浏览器本地。同名模型优先按上游通道名称匹配 provider，匹配不到时按固定优先级取价；也可以在上游编辑页的「价格 Provider」下拉框显式指定，显式选择优先，修改后立即重算价目表。参考价原始单位为美元 / 百万 Token 基础费率，按未缓存输入、缓存读取、缓存写入和输出估算，不处理上下文分档或图片单价；如配置了分时规则，会在基础估算上按请求时间乘以对应倍率，仅作估算不代表实际账单；未匹配到参考价的模型按 0 计并列在模型价格页中。总览、趋势图和模型/Key 排行会展示所选货币的估算费用。侧边栏「模型价格」页还支持分时价格规则：为指定模型配置生效星期、法定节假日（内置 2025–2027 年国务院放假安排；工作日与周末规则均排除法定节假日；每条规则可单独开关「调休上班日算工作日」，开启时调休上班的周六/日算工作日、不命中周末规则；关闭时不算工作日，按周六/周日判断，工作日规则不命中而周末规则会命中）、指定日期范围（可选）、全天生效和计费倍率，按网关时区以请求开始时间匹配，导入历史按小时桶中点估算；可同时配置夜间循环规则、周末规则、法定节假日规则和指定日期规则：指定日期规则优先于法定节假日规则，法定节假日规则优先于工作日/周末/每天规则，更具体的星期规则（如周末）优先于每天规则；相同日期范围和星期的规则时间段不能重叠。
- 用量统计：按日期、Key、模型汇总请求数、成功率、Token、输入缓存率、图片数量、估算费用和平均首 Token 延迟；总览默认显示今日，支持近 7 天、近 30 天、近 90 天、最近一年（滚动 365 天）和按年（可按年份切换历史年度）。趋势图组合展示 Token 总量、请求数、缓存命中率和估算费用，今日按小时、普通范围按天、按年按月；年度活跃度热力图按天展示 Token 或请求数分布，默认显示最近一年（滚动 365 天），也可切换历史年份查看自然年，悬停可查看当天 Token 总量、请求数和缓存命中率。六个概览指标依次为 Token 总量、缓存率、请求总数、图片输出、估算费用和平均首 Token 延迟，Token 数量以 K / M / B 等易读单位显示，悬停可查看精确值；平均首 Token 只统计已收到首个 Token 的流式对话请求。
- 缓存率口径：`缓存读取 ÷（未缓存输入 + 缓存读取 + 缓存写入）× 100%`。上游返回的 `cached_tokens` / `prompt_cache_hit_tokens` 记为缓存读取，`cache_write_tokens` / `prompt_cache_write_tokens` / `cache_creation_input_tokens` 记为缓存写入；未缓存输入为 `prompt_tokens - 缓存读取`（不小于 0）。没有输入 Token 时显示 `—`。
- 按 API Key 统计只展示仍然存在的 Key；删除 Key 后历史请求仍保留在请求记录和总用量中，但不会再作为“已删除的 Key”出现在 Key 排行里。
- 安全：单管理员登录、Argon2id 密码哈希、TOTP 二次验证、可选通行密钥（Passkey / WebAuthn）二次验证、一次性恢复码、设备信任和会话管理。

部署：

- 单二进制 Go 服务 + SQLite，前端构建产物通过 `go:embed` 内嵌。
- Dockerfile 多阶段构建。
- Docker Compose 包含 `gateway` 和 Caddy；Caddy 自动申请 TLS 证书，应用端口不暴露到公网。

明确不做/暂不做：

- 多用户、注册、分组、角色权限
- 额度、余额、充值、实际账单（模型价格和分时规则仅作参考价估算，不代表实际账单）
- 复杂的多上游按比例随机分流
- 定时健康检查、自动禁用上游
- 保存请求正文、回复正文、上传文件或生成图片
- Responses API、Embeddings、Audio、视频、图片变体等接口

## 请求转发规则

1. 客户端可用 `Authorization: Bearer <Key>` 或 `X-API-Key: <Key>` 认证。
2. 网关根据 `model` 和接口类型找到启用的路由，按**优先级数值从高到低**排序（该数值就是前面讨论中的“权重”）。
3. 每次只尝试一个上游；以下情况允许切换下一个优先级的上游：
   - 连接层错误（DNS、TCP、TLS 等，尚未收到上游响应）
   - HTTP 429
   - HTTP 5xx
   - 上游返回 401/403（上游凭据错误）
4. 以下情况**不切换**：
   - 等待上游响应超时、客户端取消、408
   - 400/404/409/413/422 等请求自身错误
   - 已经收到上游 2xx，开始向客户端发送响应之后，包括流式响应已经开始输出之后
5. 上游返回 3xx、上游 401/403 且全部尝试失败时，网关不会把误导性的上游 401 暴露给客户端，而是返回 `502` + `upstream_auth_error` / `upstream_redirect`。
6. 上游 400 等不可重试错误的响应体会直接透传给客户端，但不会写入日志。
7. 每个上游尝试都会单独记录在请求详情中，包括上游名称、上游模型、优先级、状态码、结果、耗时和错误码。
8. 流式响应开始后网关不会切换上游。如果上游在 HTTP 200 的流中发送 `error` 事件，或用 `error`、`network_error`、`content_filter` 等异常 `finish_reason` 终止，网关会把原始流继续交给客户端，同时把请求和上游尝试记录为失败（`upstream_error_event`、`upstream_stream_finish_error` 或 `upstream_content_filter`），不再误标为成功。流已开始后的错误不会自动重试，以免重复输出。

流式用量：上游配置中的“流式请求自动请求 usage”默认开启。开启后，流式对话请求会加入或覆盖 `stream_options.include_usage=true`，以便记录 Token。某些兼容服务不接受这个字段时，在「上游」中关闭该开关即可。

## 日志与隐私

请求日志只包含元数据：

- 请求 ID、时间、Key 名称、接口、对外模型、能力类型、流式标记
- 最终上游、上游模型、状态码、错误码和简短错误信息
- 耗时、客户端 IP、请求字节数、响应字节数
- Token 用量（输入、输出、合计、缓存）和图片数量
- 每个上游尝试的元数据
- 流内终止错误的错误码和安全的 `finish_reason` / 错误类型；不保存上游错误消息原文，避免其中夹带提示词或回复片段

不保存提示词、回复正文、上游请求/响应原文、原始 SSE 帧、上传文件和图片内容。后台没有正文查看入口。上游 API Key 和本地 API Key 的完整值不会出现在日志中。

请求记录目前不自动清理。只存元数据，正常个人使用增长有限。

对话测试页的历史对话仅保存在当前浏览器的 `localStorage`（按 40 个对话上限保留），不会写入数据库或上传到网关；页面中发送的提示词与模型回复同样不会被网关保存，只会以请求元数据的形式出现在请求记录中。

## 登录安全模型

| 项目 | 规则 |
| --- | --- |
| 管理员会话 | 每次登录最多 12 小时，绝对过期，不滑动续期 |
| 免二次验证的设备信任 | 从最近一次成功 TOTP、恢复码或通行密钥验证起算 7 天 |
| TOTP 验证码 | 标准 30 秒周期，允许前后一个时间步的时钟偏差 |
| 通行密钥 | 可选。密码通过后，在尚未信任的设备上可用已注册的通行密钥完成二次验证；要求用户验证（指纹、面容、Windows Hello、PIN 或安全密钥） |
| 新设备登录 | 密码通过后，使用 TOTP、通行密钥或恢复码完成二次验证 |
| 7 天内再次登录 | 密码即可，不需要再次二次验证；普通密码登录不会延长原来的 7 天信任 |
| 退出登录 | 只结束当前 12 小时会话，保留设备信任 |
| 退出并撤销此设备 | 结束当前会话，同时撤销当前浏览器信任 |
| 撤销全部设备 | 撤销所有设备信任，并使所有登录会话失效 |
| 修改密码 | 所有会话和设备信任失效；下次登录需重新完成二次验证。TOTP、恢复码和通行密钥不会被删除 |
| 重新绑定 TOTP | 需要当前密码和一个恢复码；成功后撤销其他会话/设备，并生成新的恢复码。已注册的通行密钥不会被删除 |
| 添加通行密钥 | 需要当前有效的管理员会话和当前管理员密码；最多 10 个 |
| 重命名通行密钥 | 只需当前有效的管理员会话 |
| 删除通行密钥 | 需要当前有效的管理员会话和当前管理员密码；不撤销当前会话或设备信任，不影响其他通行密钥、TOTP 或恢复码 |

补充：

- 密码使用 Argon2id 哈希，参数为 64 MiB / 3 次 / 2 并行度。
- 本地 API Key、上游 API Key、TOTP 密钥和通行密钥凭据数据（公钥、签名计数等）使用 AES-256-GCM 加密后存入数据库；主密钥来自 `MASTER_KEY`。
- TOTP 密钥设置时会产生 10 个一次性恢复码，恢复码只保存 SHA-256 哈希。
- 登录密码、TOTP、恢复码、通行密钥验证和敏感设置均有限速或失败次数保护。
- 管理会话 Cookie 使用 `Secure`、`HttpOnly`、`SameSite=Strict`，默认路径为 `/api`；设备信任 Cookie 路径为 `/api/auth`。
- 不做密码less（无密码）登录，也不提供本地跳过二次验证的开发模式；TOTP 和恢复码始终保留。

## 通行密钥（Passkey / WebAuthn）

通行密钥是**可选的、与 TOTP 并列的二次验证方式**，不是替代 TOTP。默认关闭；不配置时登录流程与以前完全相同。

### 启用配置

在 `.env` 中同时设置固定管理域名：

```dotenv
WEBAUTHN_ORIGIN=https://ai.example.com
WEBAUTHN_RP_ID=ai.example.com
```

- `WEBAUTHN_ORIGIN` 是管理后台的固定 HTTPS Origin，只能包含协议、主机名和可选端口，例如 `https://ai.example.com` 或 `https://ai.example.com:8443`；不能带路径、查询参数、片段或用户名密码。
- `WEBAUTHN_RP_ID` 必须等于该 Origin 的主机名，不带协议、路径或端口。
- 两项必须同时设置；只设置一项、Origin 不是 HTTPS（本机 `localhost` 调试除外）、使用 IP 地址、域名不匹配或格式无效时，网关会启动失败，避免用错误配置提供不可用或不安全的登录。
- 留空两项即可关闭该功能；已有通行密钥记录会保留但不可用于登录，TOTP 和恢复码不受影响。
- 浏览器通过普通 HTTPS 访问该固定域名；反向代理应正确处理 TLS 和 Host。网关不会根据请求的 `Host` 或 `X-Forwarded-*` 推断 WebAuthn 域名。

**访问边界：**

- 管理后台（登录、TOTP、通行密钥、设置、会话）只通过这个固定的 HTTPS 域名访问。
- 局域网 HTTP 只用于 `/v1` API 调用，速度更快；它不提供安全上下文，因此不要在局域网 HTTP 页面中使用管理后台或注册/验证通行密钥。
- 默认 `COOKIE_SECURE=true`，管理 Cookie 也只会在 HTTPS 页面发送。

### 登录与管理流程

1. 首次安装仍先输入管理员密码并绑定 TOTP，保存恢复码。
2. 登录后进入「设置 → 通行密钥」，点击「添加通行密钥」。添加前会再次要求输入当前管理员密码，然后由浏览器调用系统认证器（指纹、面容、Windows Hello、PIN 或安全密钥）。
3. 支持添加多个通行密钥并分别命名，例如电脑上的 Windows Hello、手机上的 iCloud/Google 密码管理器或一个硬件安全密钥。最多 10 个；可随时重命名。
4. 以后的未信任设备登录：输入密码后，可选择输入 TOTP 验证码、使用通行密钥或使用恢复码。任一方式成功都会建立新的 12 小时管理会话，并签发 7 天设备信任。
5. 删除通行密钥前需要验证当前管理员密码。删除只移除选中的凭据，不会退出当前登录、撤销设备信任或删除其他通行密钥。

通行密钥私钥和生物特征数据保存在用户的设备、系统认证器或密码管理器中，永远不会发送给服务器。服务器保存凭据 ID、显示名称，以及验证所需的公钥、签名计数和认证器状态等凭据数据；其中凭据数据使用主密钥加密后存入数据库。

### 重要语义

- **普通退出登录**只结束 12 小时管理会话；**退出并撤销此设备**只额外撤销当前浏览器的信任。两者都不删除通行密钥。
- 修改管理员密码、重新绑定 TOTP、撤销全部设备都会让会话/设备信任失效，但**不会删除通行密钥**，TOTP 也始终保留。
- 删除某个通行密钥不会自动撤销当前会话或设备信任。需要撤销登录状态时，请使用对应的退出/撤销操作。
- 通行密钥绑定固定的 RP ID（域名）。更换管理域名后，旧域名下注册的通行密钥不能直接用于新域名，需要在新域名下重新注册；TOTP 不受域名更换影响。
- 浏览器的同步状态（“已同步”“可同步”或“设备绑定”）由认证器报告。服务端不能强制密钥跨设备同步；“可同步”表示认证器声明支持备份或同步但当前尚未同步，具体由浏览器和密码管理器决定。
- 能否在同一个认证器上为用户创建多个通行密钥取决于认证器和密码管理器；通常应在不同设备或密码管理器中分别添加。
- 不使用可发现凭据做无密码登录，也不提供开发模式绕过 TOTP。即使已配置通行密钥，TOTP 和恢复码仍可用于登录和管理通行密钥。

### 浏览器支持与本地调试

需要支持 WebAuthn 的现代浏览器和安全的 HTTPS 上下文（本机 `localhost` 开发例外）。生产不允许用局域网 IP 的普通 HTTP 添加或使用通行密钥；如果浏览器不支持或页面不是安全上下文，登录页会给出提示并继续提供 TOTP/恢复码。

本地使用 `localhost` 调试时，可将管理后台地址改为 `http://localhost:3000`，并在启动前设置：

```powershell
$env:WEBAUTHN_ORIGIN = "http://localhost:3000"
$env:WEBAUTHN_RP_ID = "localhost"
```

本地 HTTP 的 `http://localhost` 例外仅用于开发验证，不能用于生产。使用 Vite 开发服务器测试通行密钥时，Origin 必须填写浏览器实际访问的地址（例如 `http://localhost:5173`），与 API 转发端口无关。

## 快速部署（Docker + Caddy + 自动 HTTPS）

前置条件：

1. 一台有公网 IP 的服务器，80、443 端口可访问（443 同时建议开放 UDP，供 HTTP/3 使用）。
2. 一个解析到该服务器的域名。
3. 已安装 Docker Engine 与 Compose v2。

步骤：

```bash
# 1. 进入项目目录（下面以 Linux 服务器示例路径）
cd /opt/llm-gateway

# 2. 准备环境文件
cp .env.example .env
```

编辑 `.env`：

```dotenv
DOMAIN=ai.example.com
ADMIN_USERNAME=admin
ADMIN_PASSWORD=请换成足够长的管理员密码
MASTER_KEY=请填入一个稳定的 32 字节随机值的 base64
TZ=Asia/Shanghai
```

生成主密钥：

```bash
openssl rand -base64 32
```

启动：

```bash
docker compose up -d --build
docker compose ps
```

也可以直接使用 GitHub Actions 发布到 Docker Hub 的镜像（首次需要先完成下面一节的 Secrets 配置）：

```bash
docker compose pull gateway
docker compose up -d
docker compose ps
```

首次启动时：

1. 打开 `https://ai.example.com`。
2. 用 `.env` 中首次写入的管理员账号和密码登录。
3. 按页面提示扫描 TOTP 二维码并输入验证码。
4. 保存一次性恢复码。
5. 可选：按上面的「通行密钥」一节配置 `WEBAUTHN_ORIGIN` / `WEBAUTHN_RP_ID` 并重启后，到「设置 → 通行密钥」添加通行密钥。
6. 到「上游」添加上游，到「模型路由」绑定模型，到「API Key」创建 Key。

注意：

- `ADMIN_PASSWORD` 只在数据库还没有管理员时用于初始化。之后请从后台「设置 → 更换密码」修改，修改后 `.env` 中的旧值不会再生效。
- `MASTER_KEY` 必须稳定保存。更换主密钥会导致原有 API Key、上游密钥和 TOTP 密钥无法解密。
- 如果未设置 `MASTER_KEY`，直接运行 Go 程序时会在 `DATA_DIR/master.key` 自动生成一个主密钥文件。Docker Compose 的 `.env.example` 采用显式设置方式。
- 管理后台忘记管理员密码目前没有控制台自助找回；请提前保管密码、恢复码，并备份数据。丢失恢复码和 TOTP 设备时，若已配置可用通行密钥仍可登录，否则将无法完成二次验证。
- 不要直接把 `gateway` 的 `3000` 端口暴露到公网。仓库中的 Compose 只暴露 Caddy 的 80/443。

## Docker Hub 自动发布

镜像仓库：[hsiangleev/llm-gateway](https://hub.docker.com/r/hsiangleev/llm-gateway)

Workflow 文件：[`.github/workflows/docker-publish.yml`](.github/workflows/docker-publish.yml)

**发布策略：只有推送 `vX.Y.Z` 形式的 Git tag 才会构建并发布 Docker 镜像。普通分支提交和 Pull Request 只运行测试，不推送镜像。**

触发规则：

- 推送到 `dev` 或 `main` 分支、或创建 Pull Request：只运行测试和构建检查
- 推送版本标签（例如 `v1.2.3`）：测试通过后校验 tag、构建并推送镜像
- 不提供手动发布入口，必须通过 Git tag 发布
- tag 必须是 `v1.2.3` 这种稳定的三段式版本号；其它形式会校验失败，不会推送

发布流程会先执行：

- 前端 `npm ci` + `npm run build`
- `go test ./... -count=1`
- `go vet ./...`
- `govulncheck ./...`

测试任务全部通过后，发布任务会校验 tag，然后把 Git tag 注入二进制版本号，登录 Docker Hub 并推送镜像。

镜像标签：

| 触发方式 | 生成的 Docker 标签 |
| --- | --- |
| 推送 `v1.2.3` 标签 | `1.2.3`、`1.2`、`latest`、`sha-<短 SHA>` |
| 提交到 `dev` / `main` 分支或 Pull Request | 无，只运行测试 |

管理后台左侧菜单会显示当前部署版本。Docker 发布时版本号来自 Git tag，例如 `v1.2.3`；直接源码构建或本地 `docker compose build` 没有传入版本时显示 `dev`。

目前只构建 `linux/amd64`。如果服务器是 ARM64，把 workflow 顶部的 `PLATFORMS` 改为 `linux/amd64,linux/arm64` 即可。

### 首次配置 GitHub Secrets

1. 登录 Docker Hub，进入 Account Settings → Security → Personal access tokens，创建一个权限为 **Read & Write** 的访问令牌。
2. 打开 GitHub 仓库 `hsiangleev/llm-gateway` → Settings → Secrets and variables → Actions。
3. 新建两个 Repository secret：
   - `DOCKERHUB_USERNAME`：`hsiangleev`
   - `DOCKERHUB_TOKEN`：上一步创建的 Docker Hub 访问令牌
4. 推送代码，然后创建并推送版本 tag：

```bash
git push origin dev
git tag -a v1.2.3 -m "Release v1.2.3"
git push origin v1.2.3
```

推送 `dev` 只会触发测试；推送 `v1.2.3` 才会触发镜像发布。

发布成功后，服务器上可以直接更新到最新发布的镜像：

```bash
docker compose pull gateway
docker compose up -d
```

`docker-compose.yml` 中的镜像名已经指向 `hsiangleev/llm-gateway:latest`。保留的 `build` 配置仍允许用 `docker compose up -d --build` 在本机构建同一镜像名。

## 添加第一个上游和模型

### DeepSeek

- 上游 Base URL：`https://api.deepseek.com`
- 上游模型示例：`deepseek-chat`、`deepseek-reasoner`
- 对外模型名可设置为 `deepseek-chat`
- 接口类型：对话
- DeepSeek 不提供生图/图片编辑接口，图片功能需要单独配置支持 OpenAI 兼容图片接口的上游。

### OpenAI 或其他 OpenAI 兼容服务

- OpenAI Base URL：`https://api.openai.com/v1`，按实际支持的模型填写上游模型名。
- 其他兼容服务按它的 API 根地址填写，通常是 `https://host/v1` 或 `https://host`。
- 系统会自动追加：
  - `/chat/completions`
  - `/images/generations`
  - `/images/edits`

Base URL 不要填写上述接口路径本身，也不要带查询参数。

### 同一个模型的多个上游

例如 `deepseek-chat` 对应两个上游：

| 对外模型 | 接口类型 | 上游 | 上游模型 | 优先级 |
| --- | --- | --- | --- | --- |
| `deepseek-chat` | 对话 | 主账号 | `deepseek-chat` | `100` |
| `deepseek-chat` | 对话 | 备用账号 | `deepseek-chat` | `10` |

请求会先尝试 100 的主账号。主账号出现连接错误、429、5xx 或上游凭据错误时，才尝试 10 的备用账号。主账号等待超时不切换。

## 调用示例

创建 API Key 后，替换下面的 `https://ai.example.com` 和 `sk-gw-...`。

### 模型列表

```bash
curl https://ai.example.com/v1/models \
  -H "Authorization: Bearer sk-gw-..."
```

### 对话（非流式）

```bash
curl https://ai.example.com/v1/chat/completions \
  -H "Authorization: Bearer sk-gw-..." \
  -H "Content-Type: application/json" \
  -d '{
    "model": "deepseek-chat",
    "messages": [{"role": "user", "content": "你好"}],
    "stream": false
  }'
```

### 对话（流式）

```bash
curl -N https://ai.example.com/v1/chat/completions \
  -H "Authorization: Bearer sk-gw-..." \
  -H "Content-Type: application/json" \
  -d '{
    "model": "deepseek-chat",
    "messages": [{"role": "user", "content": "你好"}],
    "stream": true
  }'
```

### 生图

```bash
curl https://ai.example.com/v1/images/generations \
  -H "Authorization: Bearer sk-gw-..." \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-image-1",
    "prompt": "一只坐在窗台上的橘猫，水彩画风格",
    "size": "1024x1024",
    "n": 1
  }'
```

### 图片编辑

```bash
curl https://ai.example.com/v1/images/edits \
  -H "Authorization: Bearer sk-gw-..." \
  -F "model=gpt-image-1" \
  -F "prompt=把背景换成夜晚的星空" \
  -F "image=@cat.png" \
  -F "size=1024x1024"
```

图片编辑使用 multipart 请求，网关只改写 `model`，其它字段、文件、顺序和每部分的内容类型都会保留。

错误响应采用 OpenAI 兼容的错误包装：

```json
{
  "error": {
    "message": "model not found or no available upstream for this endpoint",
    "type": "invalid_request_error",
    "code": "model_not_found"
  }
}
```

每个已认证的 `/v1` 请求响应都会带 `X-Request-Id`，可在后台「请求记录」中按请求 ID 搜索，或直接查看该行详情。

## 配置项

Go 程序读取环境变量；Docker Compose 通过 `.env` 和 `env_file` 注入。直接运行 Go 程序不会自动读取 `.env` 文件。

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `LISTEN_ADDR` | `:3000` | Go 服务监听地址 |
| `DATA_DIR` | `./data` | 数据目录，SQLite 和自动生成的主密钥文件放这里 |
| `ADMIN_USERNAME` | `admin` | 首次初始化管理员用户名；已有管理员时不会覆盖 |
| `ADMIN_PASSWORD` | 无 | 首次初始化必须提供，至少 10 个字符；初始化后由后台管理密码 |
| `MASTER_KEY` | 未设置时自动生成 | 32 字节 base64 主密钥；生产建议显式设置并稳定保存 |
| `TOTP_ISSUER` | `LLM Gateway` | 身份验证器中显示的签发者名称 |
| `WEBAUTHN_ORIGIN` | 未设置（禁用） | 可选通行密钥的固定管理后台 Origin。必须与 `WEBAUTHN_RP_ID` 同时设置；生产仅允许 HTTPS |
| `WEBAUTHN_RP_ID` | 未设置（禁用） | 通行密钥 RP ID，必须等于 `WEBAUTHN_ORIGIN` 的主机名 |
| `INTERNAL_API_BASE_URL` | 未设置（不显示） | 可选内网 API 地址，例如 `http://192.168.1.100:19353/v1`。只对已登录管理员显示在总览并支持复制；未写路径时会自动补 `/v1` |
| `COOKIE_SECURE` | `true` | 管理后台 Cookie 是否带 `Secure`；本地 HTTP 调试设为 `false` |
| `TZ` | `Asia/Shanghai` | 日志统计的本地时区 |
| `MAX_REQUEST_BODY_MB` | `64` | `/v1` 请求最大解压后大小，含图片编辑 multipart |
| `MAX_UPSTREAM_RESPONSE_MB` | `64` | 非流式上游响应可缓冲的上限；超过时改为流式透传且无法解析 Token 用量 |
| `UPSTREAM_RESPONSE_HEADER_TIMEOUT_SECONDS` | `600` | 等待上游响应头的超时；超时按规则不切换备用 |

固定业务时长在代码中：

- 管理会话：12 小时
- 设备信任：7 天
- 待完成二次验证的登录态：15 分钟
- 通行密钥挑战有效期：5 分钟
- 同一待验证登录最多 5 次 TOTP、恢复码或通行密钥验证失败

## 本地开发与构建

要求：Go 1.26.12+（标准库安全修复版本）、Node.js 24+。

### 构建前端并运行 Go 服务

```powershell
cd D:\code\github\llm-gateway

# 1. 构建前端（生成 web/dist，供 Go 内嵌）
cd web
npm ci
npm run build
cd ..

# 2. 设置本地环境（PowerShell）
$env:DATA_DIR = ".\data"
$env:ADMIN_USERNAME = "admin"
$env:ADMIN_PASSWORD = "local-admin-password-123"
$env:COOKIE_SECURE = "false"

# 3. 启动，浏览器访问 http://127.0.0.1:3000
go run ./cmd/gateway
```

本地 HTTP 调试必须设置 `COOKIE_SECURE=false`，否则浏览器不会通过 HTTP 发送管理 Cookie。`MASTER_KEY` 未设置时会在 `data/master.key` 自动生成并持久化。Docker 中的 Caddy 提供 HTTPS，`COOKIE_SECURE` 保持 `true`。

如要在本地测试通行密钥，请改用 `http://localhost:3000` 访问，并设置 `WEBAUTHN_ORIGIN=http://localhost:3000`、`WEBAUTHN_RP_ID=localhost`。`http://localhost` 的例外只用于本地开发，生产必须使用固定的 HTTPS 域名。

### 前端热更新开发

后端保持监听 `:3000`，另开终端：

```powershell
cd web
npm run dev
```

打开 Vite 输出的地址（默认 `http://localhost:5173`）。Vite 会把 `/api` 和 `/v1` 代理到 `http://127.0.0.1:3000`。手机等非 localhost 地址访问开发服务器时，浏览器可能不发送 Secure Cookie 或需要额外代理配置；TOTP 本地登录建议直接用 `http://localhost:5173`。

### 测试

```powershell
go test ./...
cd web
npm run build
```

后端测试覆盖：

- 加密、Argon2id、TOTP、恢复码、主密钥持久化
- 管理员首次设置、TOTP、恢复码、设备信任过期、退出/撤销、改密
- 通行密钥配置校验、可选启用、注册与登录挑战的一次性/会话绑定、失败限速、凭据管理和 TOTP/恢复码回退
- Key、上游、路由 CRUD 和统计查询
- 对话、SSE 流式转发与 Token 用量提取
- 图片生成、图片编辑 multipart 与 `model` 字段改写
- 优先级故障切换、400 不切换、上游 401 归一化、超时不切换
- 日志不包含请求/响应正文与密钥

## 目录结构

```text
llm-gateway/
├── cmd/gateway/               # Go 入口
├── internal/
│   ├── config/                # 环境变量配置
│   ├── secure/                # AES-GCM、Argon2id、TOTP、恢复码
│   ├── store/                 # SQLite、迁移、CRUD、请求日志与统计
│   └── server/                # 管理 API、认证、转发、SSE、multipart
├── web/                       # React + Vite 管理后台；dist 会被 Go 内嵌
├── Dockerfile
├── docker-compose.yml
├── Caddyfile
├── .env.example
└── README.md
```

## 安全与运维提醒

- 这是一个公开入口且没有额度限制：API Key 一旦泄露，他人都可以消耗你的上游额度。请为不同用途生成不同的 Key，泄露时立即禁用或删除。
- 禁用或删除 API Key 后，新请求会立即被拒绝；已经进入上游、特别是已经开始流式返回的请求不会被中断。删除 Key 也不会让已经复制到别处的明文 Key 失效，只是网关不再接受它。
- 完整 API Key 可以在管理后台查看，因此请把管理员密码、TOTP 设备和恢复码当作核心凭据保护。
- `MASTER_KEY`、`.env`、`DATA_DIR` 中的数据库要一起备份并限制访问权限。丢失主密钥将无法解密保存的上游密钥、本地 Key 和 TOTP 密钥。
- 上游 Base URL 建议始终使用 HTTPS。如果填 `http://`，网关会把对应的上游 API Key 明文发送到该地址；仅建议用于本机或可信内网联调。
- 建议只通过 HTTPS 域名访问后台，不要额外把应用容器的 `3000` 端口发布到公网。
- Caddy 自动签发证书依赖域名解析和 80/443 可达。如果使用 Cloudflare、CDN 或已有反向代理，请按实际拓扑调整证书方式和 `docker-compose.yml` 的端口。
- 管理后台登录安全已经包含 TOTP、可选通行密钥、失败限速与会话过期；上游 Key 写权限只暴露在管理后台，不会出现在 `/v1` 响应中。
- 生图测试页的图片代理 `/api/playground/image` 只对登录后的管理员会话开放，不回传 Cookie，拒绝内网/环回/链路本地/保留地址并限制 20 MiB 与栅格图片类型（不放行 SVG），避免成为内网探测（SSRF）或被同源 SVG 脚本利用的入口；外链图片 URL 过期后历史记录不会自动重新下载。

## 备份与升级

使用 Docker 命名卷时，主要持久化数据：

- `gateway-data`（容器内 `/data`）：`gateway.db`、SQLite WAL 文件；若未显式设置 `MASTER_KEY`，还可能包含 `master.key`
- `caddy-data`：Caddy 证书和账户数据

升级前备份数据卷和 `.env`。更新代码后：

```bash
git pull
docker compose up -d --build
```

使用 Actions 发布的版本时，可以把最后一行换成：

```bash
docker compose pull gateway
docker compose up -d
```

数据库迁移会在启动时自动执行。
