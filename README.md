# WorkBuddy2API（本地维护版）

> WorkBuddy CN（CodeBuddy / copilot.tencent.com）+ 海外版（workbuddy.ai）的 OpenAI 兼容反向代理，支持 OAuth 登录、多账号双区轮转、工具调用与流式响应。

## 本地部署卡（2026-09-19）

| 项 | 值 |
|---|---|
| 上游来源 | **原仓库 `Sliverkiss/workbuddy2api` 已删库（404）**，本项目是在此基础上的自维护分叉：`git remote` 的 origin 已失效，**不能 `git pull` 同步**，所有改动以 CHANGELOG.md 为准。可参考的同源继承仓库：`HanawaBanana/workbuddy2api`（Go，最接近）、`ardeyouxipianyi/workbuddy2api-hub`（Python，架构不同，不可直接合并；其 README 于 2026-10-23 声明上游收紧非官方客户端识别并转入低频维护） |
| 服务地址 | `http://127.0.0.1:8091/v1`（OpenAI Chat Completions 兼容，支持 tools） |
| 鉴权 | 主 key 见 `config.json` 的 `api_key`（自动路由）；分区 key 见 `region_keys` 的 `cn` / `global`（强制对应区额度池）；附加密钥 `wb-sk-*` 可在 `/admin` 密钥管理页签发 |
| 控制台 | `http://127.0.0.1:8091/admin`（五页控制台：运行概览 / 账号池 / 密钥管理 / 模型白名单 / 请求日志；用量图表 + 日历回看，账号标 CN/INTL 区） |
| 启停 | 桌面快捷方式 `WorkBuddy Proxy`（launch.vbs 一键直达，自动拉起服务）；或 `start-workbuddy.cmd` / `stop-workbuddy.cmd`（watchdog 守护） |
| 登录 | `login-workbuddy.ps1`（国内默认；海外 `.\login-workbuddy.ps1 -Site intl`） |
| 区域 | `region: "all"` 双区混跑：国内+海外账号同池，模型按所属区路由 |
| 模型 | GLM / DeepSeek / Kimi / MiniMax 等，白名单在 `/admin` 勾选管理（两区开关独立） |
| 积分 | 国内约 699/700，自动签到 09:00 / 21:00（两区各自签到，向后随机抖动 0~15 分钟） |
| 工具调用 | ✅ 完整支持（本机执行，agent 后端可用） |
| 请求体上限 | **32 MiB**（`handler.go` `maxBodyBytes`）；超限返回 413 `request_too_large` |
| 已知问题 | 详见 CHANGELOG.md（最新 v20.0.3：11-128 封锁面实测复核 + 冗余自映射规则清理；上游 Sliverkiss 仓库已删，本项目为自维护分叉） |

## 功能特性

- 🔐 **OAuth 登录** — 通过 `/v2/plugin/auth/state` 设备授权流程获取凭证，支持 token 自动刷新
- 🔄 **多账号轮转** — 三因子加权随机选号（credits ×闲置×成功率），防热点 + 防惊群（100ms 窗口）
- 🛠 **工具调用** — 完整支持 OpenAI tools/tool_choice，流式 `tool_calls` 按 index 合并
- 📡 **流式 + 非流式** — 上游 SSE 透传；非流式本地聚合（上游拒绝非流式请求）
- ⏰ **定时签到** — 每日 09:00 / 21:00 自动签到 + 积分查询（整点向后随机抖动 0~15 分钟，
  `checkin_jitter_minutes` 可调；准点定时是最直白的机器特征），积分耗尽账号次日 04:00 自动恢复
- 📊 **积分监控** — `/admin` 控制台一键查询全部账号剩余/总量/百分比
- 🖥 **管理台（v18 重做）** — 亮色五页控制台（运行概览/账号池/密钥管理/模型白名单/请求日志），
  侧栏 hash 路由 + 移动端响应式；纯 CSS 用量图表（今日/累计卡片、7 天 Token 趋势柱状图、
  模型分布环形图）+ 历史日历回看 30 天；Token 数显示 K/M/B 梯度，亿级附「≈ X.X亿」小字注记
- 🔑 **多密钥管理** — 主 key 之外可签发/停用/删除附加密钥（`wb-sk-*`，即时生效）；CN/INTL 分区专用 key 展示复制
- 🖱 **桌面直达（v18.1）** — 双击桌面图标打开 Chrome 应用窗（无地址栏、独立 profile）；服务未启动自动拉起，
  停止服务自动关窗；无黑窗
- 🔑 **登录工具** — `login-workbuddy.ps1` 交互式登录（Windows 原生），落盘即生效
- 🏗 **Docker 部署** — 一键 `docker compose up`，healthcheck 常驻
- 📈 **请求级日志** — `/admin` 请求记录表（seq/模型/首字/耗时/uid/tokens/积分）+ 500 条环形持久化，
  前端筛选/分页/CSV 导出；另落盘按「天 × 模型」聚合的用量统计（`data/stats.json`，保留 30 天）
- 🏥 **健康检查** — `/healthz` 无健康账号时返回 503，可接负载均衡器
- 📉 **状态汇总** — `/status` 返回 total/healthy/cooling/disabled 计数 + 每账号完整画像

## 快速开始

### 1. 克隆 & 配置

```bash
git clone https://github.com/Sliverkiss/workbuddy2api.git
cd workbuddy2api
cp config.example.json config.json
# 编辑 config.json，设置 api_key
```

### 2. 添加账号

```bash
./login.sh
# 打开浏览器登录 → 按 y → 自动落盘 auths/ → 重启容器
```

> **添加海外版（workbuddy.ai）账号**（Windows 本地部署）：
> ```powershell
> .\login-workbuddy.ps1 -Site intl
> ```
> 浏览器扫码登录后凭证同样落盘 `auths/`（domain=www.workbuddy.ai，服务自动识别为 INTL 区）。

### 3. 启动服务

```bash
docker compose up -d --build
```

### 4. 验证

> **端口以 `config.json` 的 `listen` 为准**：本机脚本部署为 `127.0.0.1:8091`，出厂默认（Docker / `config.example.json`）为 `:7863`。下方示例沿用上游默认端口，本机执行时请替换为 8091。


```bash
# 模型列表
curl -s http://localhost:7863/v1/models -H "Authorization: Bearer your-api-key"

# 账号状态（汇总 + 每账号详情）
curl -s http://localhost:7863/status -H "Authorization: Bearer your-api-key"

# 健康检查（无健康账号时 503）
curl -s http://localhost:7863/healthz

# 聊天补全（流式）
curl -sN http://localhost:7863/v1/chat/completions \
  -H "Authorization: Bearer your-api-key" \
  -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hi"}],"stream":true}'

# 聊天补全（非流式，本地聚合）
curl -s http://localhost:7863/v1/chat/completions \
  -H "Authorization: Bearer your-api-key" \
  -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hi"}],"stream":false}'
```

## 配置说明

> **权威字段定义见 [`config.example.json`](config.example.json)**：它是当前 schema 的唯一权威，下方样例与之保持一致。`cp config.example.json config.json` 即可得到完整默认配置。

```json
{
  "listen": ":7863",
  "api_key": "your-api-key-here",
  "auth_dir": "./auths",
  "state_file": "./data/state.json",
  "region": "all",
  "model_allowlist": [],
  "region_keys": {
    "cn": "",
    "global": ""
  },
  "api_keys": [],
  "cooldown": {
    "soft_rate": "60s"
  },
  "schedule": {
    "checkin_hours": [9, 21],
    "checkin_jitter_minutes": 15,
    "keepalive_hours": [22]
  },
  "upstream": {
    "timeout_seconds": 120
  },
  "identity": {
    "ua_cn": "WorkBuddy/5.8.3 WorkBuddy/5.8.3 CLI/2.161.0",
    "ua_global": "WorkBuddy/5.8.4 WorkBuddy/5.8.4 CLI/2.161.0"
  },
  "features": {
    "sanitize_blacklist_fingerprints": true
  },
  "upstash": {
    "url": "",
    "token": ""
  },
  "pool": {
    "max_in_flight": 3,
    "breaker_threshold": 3,
    "breaker_cooldown": "30m",
    "breaker_cooldown_max": "6h",
    "idle_weight_per_hour": 0.5,
    "idle_weight_max": 5.0
  },
  "session_sticky": {
    "enabled": true,
    "ttl": "30m",
    "gc_interval": "5m"
  }
}
```

> 字段说明（v20.0 新增两个）：
> - `schedule.checkin_jitter_minutes`：签到/保活在整点基础上向后随机偏移 0~N 分钟（默认 15，0 = 准点）。准点、分秒不差的定时请求是最直白的机器特征，官方客户端不会这样。
> - `identity.ua_cn` / `identity.ua_global`：出站客户端 UA（留空 = 用编译期默认，即上文对齐的官方当前版本）。上游按 UA 版本号识别「是否官方客户端」，官方发版后在这里改字符串即可，无需重新编译。两区版本号不同，勿共用一条。

**注意**：`cooldown.hard_credit` / `cooldown.err_threshold` / `cooldown.err_cooldown` 三个历史键已退役。硬冷却固定为**次日 04:00**（本地时区，`CooldownUntilTomorrow4AM`），连续错误语义并入熔断器（`pool.breaker_threshold` 触发指数退避）。旧配置中的这些键因 JSON 未知字段被自然忽略，不报错。

## 账号轮换与冷却策略

### 状态机

```
Healthy → Cooling → (签到恢复) → Healthy
   ↓           ↑
Disabled ←────┘ (session 死亡 / 上游封号，永久)
```

### 错误分类

| 错误类型 | 冷却策略 | 恢复方式 |
|---|---|---|
| **402 + 余额关键词** | 冷却到**次日 04:00** | 签到任务（09:00/21:00，带抖动）自动恢复 |
| **429 限流** | 60s 短冷却 | 到期自动恢复 |
| **6004 当日额度耗尽**（code 判别 + 中英文案） | 只封该账号下的**这一个模型**，冷却到上游给的重置时刻（UTC+8）；解析不到退次日 04:00 | 到点自动解封；换其他模型立即可用 |
| **401 + session 死亡** | **永久禁用** | 人工重新登录 |
| **11140 账号封禁**（code 判别 + 「账号存在异常行为」中英文案） | **永久禁用** + stderr 醒目日志，立即停止轮转 | 不可自愈，人工申诉/处理后重新登录 |
| **404 上游偶发** | 60s 短冷却（不累计错误计数） | 到期自动恢复 |
| **5xx 上游故障** | 喂熔断计数（`pool.breaker_threshold` 触发指数退避熔断） | 熔断到期自动恢复 / 成功清零 |
| **网络抖动** | **不计失败**，立即换号重试 | 即时 |

### 挑选策略

1. **状态过滤**：Disabled / Cooling / 熔断 / 在途占满 不选
2. **Top-5 候选**：按三因子权重降序取前 5（credits 只是权重的一个因子，闲置补偿与成功率同样决定谁进短名单）
3. **三因子加权随机**：权重 = credits 比例 ×10 + 闲置补偿 + 成功率 ×3（credits 全 0 仍按闲置+成功率加权）
4. **防惊群**：跳过 100ms 内刚被选中的账号（除非 top5 全部刚被用过，退回 LRU）

## 账号池 v3

在 v2 基础上吸收外部项目成熟设计，引入四块能力：

- **熔断器（指数退避）**：连续 `pool.breaker_threshold` 次失败熔断，退避 `breaker_cooldown × 2^retryCount` 封顶 `breaker_cooldown_max`；成功清零。单一连续失败计数器 `fails`，签到解冻只清冷却（余额恢复）不动熔断——熔断作为"连续 5xx"信号要到退避到期或下次 chat 成功才恢复。
- **三因子加权选取**：`credits 比例 ×10 + idleWeight + successRate ×3`。闲置补偿每小时 `+idle_weight_per_hour`（封顶 `idle_weight_max`），成功率无记录给中性 1.5。
- **在途租约**：单账号并发上限 `pool.max_in_flight`（0 = 不限），`Pick` 跳过占满账号。
- **会话粘性路由**：同一 `metadata.conversation_id`/`conversation_id`/`metadata.user_id` 尽量绑定同一账号，TTL 滚动续期；请求失败自动解绑回落轮换，请求成功后会话绑定**跟随最终成功号**。
- **全冷却兜底**：无 healthy 账号时从冷却账号选最早到期者顶班（禁用与余额耗尽号永不参与）。

### Redis（Upstash）镜像

- 配置 `upstash.url/token`（空 = 纯内存模式，一切功能照常，只打一条启动警告）。
- Redis 仅做异步镜像（粘性会话映射防重启丢失 + 池状态快照恢复备份），**不在请求热路径同步调用**。
- 池状态快照：每次本地 `state.json` 落盘同步镜像一份到 Redis（带 `saved_at`）；启动时**择新恢复**——Redis 快照比本地新才采用，否则本地优先。
- `/status` 透出 `redis_mode`（`upstash`/`noop`）与池级 `sticky_sessions`。

### 请求级日志

每个 `/v1/chat/completions` 请求结束后打一行表格日志到 stdout：

```
| #001 | 18:31:31 | deepseek-v4 | stream | 200 | uid=0851ce35 | TTFB=801ms | tok=60 | 23.5tok/s | total=2.6s |
```

字段说明：
- `#001`：请求序号（进程级 atomic counter）
- `TTFB`：首 token 到达时间（stream 模式）
- `tok`：输出 token 数（从上游 usage.completion_tokens 精确读取，非估算）
- `uid`：账号 UID 前 8 位

## 工具脚本（Windows 本地）

| 脚本 | 用途 |
|---|---|
| 桌面快捷方式 `WorkBuddy Proxy` | 双击直达 admin：服务未启动先拉起，再开 Chrome 应用窗（指向 `launch.vbs`） |
| `launch.vbs` | 同上的一键启动入口本体（无黑窗；Chrome 缺失时回退默认浏览器） |
| `start-workbuddy.cmd` | 启动（watchdog 守护，无窗口）；成功后自动开 admin 应用窗 |
| `stop-workbuddy.cmd` | 停止（watchdog + proxy 双杀 + 关闭 admin 应用窗） |
| `scripts/make-shortcut.ps1` / `set-icon.ps1` | 一次性：建桌面快捷方式 / 换项目图标（icon.ico） |
| `login-workbuddy.ps1` | OAuth 登录，落盘 auths/（替代上游 login.sh，Windows 原生） |
| `/admin` 控制台 | 概览图表 / 密钥管理 / 批量签到 / 白名单 / 请求日志（已内置，替代 signin.sh、credit.sh） |

> 上游自带的 `login.sh` / `signin.sh` / `credit.sh` 为 bash 脚本，Windows 本地部署已移除，功能由上表覆盖。
>
> `scripts/sync-auths.sh` 同为上游自带（依赖 Docker + `cpa-manager-plus` 容器从容器内拷 auth），
> 本机为原生 Windows 部署、无 Docker，**该脚本在本机用不上**，保留仅为与上游同步。

## API 端点

| 端点 | 鉴权 | 说明 |
|---|---|---|
| `POST /v1/chat/completions` | Bearer | OpenAI 兼容聊天补全（流式/非流式） |
| `GET /v1/models` | Bearer | 模型列表（动态拉取 + 静态兜底） |
| `GET /status` | Bearer | 账号状态汇总（total/healthy/cooling/disabled 计数 + 每账号详情，含模型级冷却 `model_cooling`） |
| `GET /healthz` | 无 | 健康检查（无健康账号时 503） |

### `/admin` 控制台端点

页面 `GET /admin` 为纯静态壳，**无鉴权**；`/admin/api/*` 中**读接口无鉴权、写接口要 Bearer**
（设计理由：服务只绑 `127.0.0.1`，且首次打开页面时浏览器尚无 key，放开读接口才能自动回填 key）。

| 端点 | 鉴权 | 说明 |
|---|---|---|
| `GET /admin` | 无 | 控制台页面（静态 HTML 壳，v18 起为五页 SPA，零外部依赖） |
| `GET /admin/api/overview` | 无 | 概览：key（主/分区/附加）/账号池/健康/模型白名单/签到状态/运行时长 |
| `GET /admin/api/requests` | 无 | 请求日志，`?limit=N`（默认 20，上限 500） |
| `GET /admin/api/stats` | 无 | 用量统计：今日/累计汇总、7 天趋势、模型分布、`available_dates` + `day_details`（日历回看；落盘 `data/stats.json`，保留 30 天） |
| `POST /admin/api/checkin` | Bearer | 立即执行一轮签到 + 余额刷新 + 解冻（同步执行，响应返回即完成） |
| `POST /admin/api/restart` | Bearer | 延迟退出，watchdog 自动拉起 |
| `POST /admin/api/stop` | Bearer | 停止服务（不自动拉起，需手动 `start-workbuddy.cmd`） |
| `POST /admin/api/key` | Bearer | 修改主 API key |
| `POST /admin/api/models` | Bearer | 设置模型白名单（即时生效 + 写回 config.json） |
| `POST /admin/api/keys/create` | Bearer | 新建附加密钥（`wb-sk-*` 随机生成，写回 config.json，即时生效） |
| `POST /admin/api/keys/update` | Bearer | 启用/停用附加密钥（停用立即 401） |
| `POST /admin/api/keys/delete` | Bearer | 删除附加密钥（立即失效） |

## 稳定性设计

- **风控指纹（v20.0，2026-10 封号潮应对）**：
  - 渠道头族：chat 出站恒带官方客户端会话头族（`X-Conversation-ID` / `X-Conversation-Request-ID` /
    `X-Conversation-Message-ID` / `X-Request-ID` / `X-Root-Request-ID` / `X-Trace-ID`，
    值取 body 会话键或随机 32-hex）+ `X-CodeBuddy-Request: 1`——上游 Intl 网关 2026-10-19 起缺头即
    11128「渠道校验失败」拒收（实测只验存在性不验值，单头不够需整族）。
    v20.0 起轮级 ID（Request/Root/Trace）按会话缓存、同一轮内稳定，修复原「每请求随机」的血缘破绽。
  - 身份版本：双区 UA 对齐官方当前版（CN `WorkBuddy/5.8.3 WorkBuddy/5.8.3 CLI/2.161.0`、
    INTL `WorkBuddy/5.8.4 WorkBuddy/5.8.4 CLI/2.161.0`），可在 `config.json` 的 `identity.ua_cn` /
    `identity.ua_global` 覆盖（官方发版免编译对齐）；版本过旧会被判非官方客户端。
  - 内容指纹：`sanitize_scope.go` 对 **system/developer 限定作用域**的品牌词中性化
    （正则 `(?i)deepseek[ \t_-]*harness` → `the runtime`，连字符/下划线/空格串形态一并覆盖）。
    **user / assistant / tool 内容与 `tools[]` 描述一律不碰**——2026-11-04 逐条实测：这些位置
    出现品牌词仍返回 200，只有 system 里的精确形态被拦；扩大作用域既无收益又会改坏用户数据。
    既有 Claude/Codex 指纹层不变。
  - 封号熔断：上游 11140「账号存在异常行为，已被限制使用」→ `ErrBanned` → 立即禁用该账号
    （封号不可冷却自愈，继续轮转只会加重处置）。
  - 签到抖动：`schedule.checkin_jitter_minutes`（默认 15）打散整点准点签到；账号并发
    `pool.max_in_flight` 控制在近官方客户端量级（出厂 3，本机 4）。签到/积分/模型列表不加会话头（社区证据：仅推理接口被拦）。
- **防雪崩**：上游 429/404/5xx 轮转换号重试；**400 请求体错误直接透传**（换号必然同败，不烧轮转预算——v18.4）
- **请求体上限**：`maxBodyBytes` = 32 MiB，超限由 `http.MaxBytesReader` 返回 **413 `request_too_large`**
  并落 stderr 日志。**勿改回 `io.LimitReader`**——它会静默截断超限请求体，使 JSON 变半截、
  被下游误报成「model 缺失 / 白名单错误」（v16 修复的真实故障，排查代价极高）。
- **错误分流**：网络层错误不计失败（避免抖动连坐）；HTTP 5xx 喂单一连续失败计数器，达 `breaker_threshold`（默认 3）触发指数退避熔断
- **请求日志**：表格日志（seq/TTFB/uid/tokens/latency）便于排查慢请求
- **连接池**：`MaxIdleConnsPerHost=20` 减少 TLS 握手
- **凭证续期**：token 临近过期自动 refresh，失败禁用账号
- **状态持久化**：`data/state.json` dirty flag + 5s 周期异步落盘，进程退出前强制 flush
- **防惊群**：100ms 窗口内不重复选中同一账号（高并发时打散热点）

## 开发

### 测试

```bash
go build ./...
go test ./... -count=20   # 20 次全绿（无 flake）
go vet ./...
```

> **关于 `gofmt -l .`**：本仓库文件为 CRLF 行尾（`core.autocrlf=true` 的 Windows 工作区），
> 故 `gofmt -l .` 会把**全部** `.go` 文件标记为需重写。这是行尾格式差异、**非代码格式缺陷**：
> 将任一文件转为 LF 后 `gofmt -l` 即为空（已实测验证）。如需本地校验格式，
> 先把文件行尾转成 LF，或 `git config core.autocrlf false` 后重新检出。

### 代码结构

```
cmd/
  server/     # 主服务入口
  login/      # OAuth 登录工具
  credit/     # 积分查询工具
  signin/     # 批量签到工具
internal/
  auth/       # auth 文件解析 + token 刷新
  pool/       # 账号池（状态机 + 冷却 + 熔断 + 持久化）
  redisstore/ # Upstash Redis 异步镜像（可选，空配置 = Noop 纯内存）
  scheduler/  # 定时签到 + 积分查询
  session/    # 会话粘性路由（conversation_id → uid 绑定）
  server/     # HTTP handler + 请求日志 + /admin 控制台
  upstream/   # 上游 API 封装（chat/billing/auth + 指纹脱敏）
```

## 免责声明

本项目仅供学习和研究使用。使用者需遵守 WorkBuddy / CodeBuddy 的服务条款，自行承担使用风险。作者不对任何因使用本项目产生的直接或间接损失负责。

## License

MIT
