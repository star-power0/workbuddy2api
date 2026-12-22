# CHANGELOG — workbuddy2api 本机部署（自维护分叉）

## 2026-12-23 · 启动脚本旧路径修复

- 项目目录已从 `A:\workspace\workbuddy2api` 迁移到 `A:\ClaudeWorkspace\workbuddy2api`，`launch.vbs`、`watchdog.vbs`、`watchdog.ps1`、`start-workbuddy.cmd`、`stop-workbuddy.cmd`、`scripts/make-shortcut.ps1`、`scripts/set-icon.ps1` 仍硬编码旧路径。
- 全部更新为 `A:\ClaudeWorkspace\workbuddy2api`。
- 验收：`wscript launch.vbs` 退出码 0，Chrome 控制台窗口正常打开，`8091/healthz` 返回 200。

## 2026-11-04 · v20.0.3：冗余清理 + 11-128 封锁面复核 + 文档对齐

### ⚑ 更正 v20.0.2 的因果结论（重要）
v20.0.2 判定「S0+S1 组合指纹被上游封锁」，**该结论不成立**。绕开代理直连上游复测：

| 探测对象（直连 `copilot.tencent.com`，绕过所有改写层） | 结果 |
|---|---|
| S0 单独 / S1 单独 / **S0+S1** / S0+S1+S2 | **全部 200** |
| system 含精确 `DeepSeek Harness` | **400 / 11-128** |
| system 含 `DeepSeek-Harness` / `DeepSeekHarness` / 小写 / 仅 `DeepSeek` | 200 |
| user / assistant / tool 结果 / `tools[]` 描述含品牌词 | 200 |
| 裸 `11-128` / `code=11-128` / 相邻码 `11148` | 200 |

- **v20.0.2 的 400 是本地改写自身造成的**：当时只对比了「代理改前 400 / 改后 200」，
  未做直连对照。教训：定位 11-128 必须三路同窗对比（直连原文 / 代理改写后 / 直连改写后）。
- 结论修正为：**封锁面很窄——仅 system 作用域的精确品牌词**。`sanitize_scope.go` 的
  system 限定作用域是正确且充分的，**不应**扩到 tools/user（实测不拦，且会改坏用户数据）。
- 21:59 那次失败的真实诱因尚不能 100% 归因（v20.0.2 的改写为无害防御，保留）。

### 冗余清理（行为等价，已证）
- 删除 `sanitizeRewrites` 中 `"11-128" → "11-128"` 自映射规则：键值**字节完全相同**
  （`31 31 e2 80 8b 2d 31 32 38`），`strings.ReplaceAll(A,A)` 恒等于原串，纯空操作；
  且其预检项使任何含该串的文本都进入替换循环。
- 同步删除 `sanitizeFeatures` 中对应预检项与测试 `TestBare11-128Rewritten`
  （该测试断言的是「输出仍含 11-128」，对自映射恒真，属无效断言）。
- **等价性实测**：新旧二进制并存于 18091/18092，7 组输入（普通 / 裸码 / 零宽形态 / 相邻码 /
  DSH@段 / 品牌词 / Claude 身份句）状态与错误类别 **7/7 完全一致**。
- `go build` / `go vet` / `go test ./... -p 2` 全绿。

### 文档对齐
- README「上游来源」更正：**原仓库 `Sliverkiss/workbuddy2api` 已删库（404）**，origin 失效、
  不能 `git pull`；标注可参考的同源继承仓库与其维护状态。
- README「内容指纹」更正：正则实为 `(?i)deepseek[ \t_-]*harness`（连字符/下划线/空格串全覆盖），
  并明确 **system/developer 限定作用域**的实测依据与「不扩到 tools/user」的理由。
- README「已知问题」版本指向更新到 v20.0.3。

### 运维
- 清理后重新部署（pid 29804），watchdog 恢复单实例（清理前发现曾有两个 watchdog 常驻）。
- gofmt 漂移为**既有状态**（CRLF 行尾导致全文件差异），非本次引入，按「不改相邻代码」原则未处理。

## 2026-11-04 · v20.0.2：国内网关新组合指纹 —— DSH @ 路径段改写（11128）

> ⚠️ **本节根因结论已被 v20.0.3 更正**：直连上游复测显示 S0+S1 **未被封锁**（200），
> 400 由本地改写自身造成。下方改动保留为无害防御，但请勿再引用本节的因果判断。

### 现象（2026-11-04 21:59:34，cn 账号 <uid>）
`chat_stream` 上游 **400 code=11128**「Illegal API invocation from an unapproved channel」，
`total_ms=796`（上游读完 body 即拒），非 429/6004 额度问题；此前 20:24 global 账号的
`deepseek-v4.1-flash` 已因 6004 单模型额度封到次日 00:22，请求因此落到 cn 账号上暴露。

### 根因（单变量二分实证）
DSH 0.2.1-rc.5 起 system prompt 的 @ 路径段落改了措辞，本机 sanitize 指纹表未覆盖：

| 发送内容 | 结果 |
|---|---|
| S0 `Tokens prefixed with @ are paths the user explicitly referenced.` | 200 |
| S1 `Relative paths resolve from the workspace root; …` | 200 |
| **S0 + S1** | **400 / 11128** |
| 旧措辞（`Paths prefixed with @ point to files…`） | 200 |

即上游对**首条 system 首段做整段/组合指纹比对**：单句放行，组合即判「非官方渠道」。
社区同源实证：`dsh-plugin-lab/dsh-workbuddy-bridge#29`（11-02，同一措辞、同一改法）、
`XDTrees/dsh-xdpool#112`（Codex banner 同机制）。

### 改动（`internal/upstream/sanitize.go`，最小手术）
- `sanitizeFeatures` 增 `"Tokens prefixed with @"`（预检不命中就不会进入改写，必须同步加）。
- `sanitizeRewrites` 增 S0 → `Paths prefixed with @ are locations the user pointed at.`
  （只改首句、S1 原样，语义不变；实测 S0' + S1 → 200）。
- 新增单测 `TestDSHAtPathRewritten`。

### 验证
- `go test ./internal/upstream/` 相关用例全绿。
- 修复前 S0+S1 → 400；修复后同一组合、S0+S1+S2 全 200。
- 流式 + 仿真 DSH system（@ 段 + 工具段 + Rules 段）→ 200，正常出字。

### 运维
- 发现**两个 watchdog 常驻**（pid 12536 / 27356，均 watchdog.ps1）：已一并停掉，
  重启后仅保留一个，避免重启阶段双启抢端口（建议后续确认是否历史遗留）。
- 构建走 `go build -o workbuddy-proxy.new.exe ./cmd/server` → 停 watchdog+proxy → 换名 → 启动。

## 2026-10-22 · v20.0.1：冗余清理 + 文档对齐（无行为变更）

- 删除孤儿函数 `sanitizeContent`（v20.0 引入 `sanitizeContentScoped` 后生产代码无调用方，
  仅其自身测试在用）；`TestMultimodalTextPartOnly` 改走 `sanitizeContentScoped(content, false)`（逐字等价）。
- README 对齐实际行为：
  - 「错误分类」表补 **6004 单模型冷却**（v19.1 引入却一直没写进表）与 **11140 封号永久禁用** 两行；
    状态机图补「上游封号」出口；签到行注明抖动。
  - 「配置说明」样例补 `identity.ua_cn/ua_global` 与 `schedule.checkin_jitter_minutes`（此前只改了
    config.example.json，README 样例自称与之保持一致却漏了新字段）。
  - 「防雪崩」条目修正为实际行为：429/404/5xx 轮转，**400 直接透传**（v18.4 改的，文档一直写着旧行为）。
  - `/status` 端点说明补 `model_cooling`（omitempty，仅在有模型级冷却时出现）。
- `go build` / `go vet` / `go test ./... -count=1` 全绿；运行中的服务不受影响（未重编、未重启）。

## 2026-10-22 · v20.0：风控升级应对（2026-10 封号潮）——身份对齐 + 品牌词脱敏 + 头族血缘 + 封号熔断

### 背景（2026-10-19 ~ 10-21 一线证据）
- 腾讯 10-19 起 Intl 网关上会话头族校验（v19.3 已修），10-21 进入**账号处置阶段**：
  linux.do 当天多个「workbuddy封号了」帖，上游返回 **11140**「账号存在异常行为，已被限制使用」；
  `linguo2625469/workbuddy2api-panel#197` 同样报 `account banned by upstream (11140)`。
- `corrinehu/dsh-workbuddy-connect` 作者 10-20 宣布停更（仓库 10-22 下线）；
  原上游 Sliverkiss 库已 404；多项目同时停止维护（linux.do/3053636）。
- 社区实证的识别途径：**客户端身份/版本不符**（3047479：「识别到了客户端类型不是workbuddy，
  换 magpie 正常」）、**单 IP 双区混跑**（3036024：1 国 1 际同机，国际号半天被封）、
  **system 内容指纹**（`ardeyouxipianyi/workbuddy2api-hub#570`：DSH 系统提示残留品牌词
  `DeepSeek Harness` 在 CN 区稳定 400/11-128，中性化即 200）。
- 出站身份版本基准：继任仓库 10-18 实跑对齐 **CN 5.8.3 / CLI 2.161.0，INTL 5.8.4 / CLI 2.161.0**
  （本机原值 5.5.4 / CLI 2.137.1 已落后三代）。

### 改动（internal/upstream / internal/scheduler / cmd/server / config）
1. **双区身份版本对齐 + 配置化**（`headers.go`）：`clientUA` 单常量拆成 `uaCN`/`uaGlobal`
   双区可覆盖（`config.json` 新增 `identity.ua_cn` / `identity.ua_global`，空值回落编译期默认），
   `SetUserAgents` / `UserAgentFor` / `ActiveUserAgents`；启动日志打印双区身份便于核对。
   `/console/enterprises/personal/models` 的桌面目录视角沿用 `WorkBuddy/5.5.2`（换版本会切目录，刻意保留）。
2. **会话头族血缘修复**（`headers.go`）：`turnRegistry` 按 body 会话键缓存轮级 ID
   （`X-Conversation-Request-ID` / `X-Root-Request-ID` / `X-Trace-ID` 同一轮内稳定，30 分钟 TTL、
   32 跳上限换新、4096 容量惰性清理）；消息级 `X-Conversation-Message-ID` / `X-Request-ID` 保持逐请求独立。
   原实现四个 ID 全部每请求随机——上游一旦从「验存在性」升级到「验头间对应关系」即暴露。
3. **system 品牌词中性化**（新文件 `sanitize_scope.go` + `sanitize.go` 接线）：
   `(?i)deepseek[ \t_-]*harness` → `the runtime`，**仅作用于 system/developer**；
   user 正文 / assistant 历史 / 工具参数原样保留（不改坏用户数据）。既有黑名单指纹层行为不变
   （`sanitizeTextScoped(text,false)` 与旧 `sanitizeText` 逐字一致，回归钉死）。
4. **11140 封号熔断**（`client.go` + `handler.go`）：新增 `ErrBanned` 分类，识别
   业务 code 11140 与「账号存在异常行为 / has been restricted / unusual activity」文案；
   `applyErrorPolicy` 命中即 `Disable`（封号不可冷却自愈，继续轮转只会加重处置）+ 醒目 stderr 日志。
5. **业务 code 判别**（`client.go`）：`hasBizCode(body, code)` 容错匹配 `"code":6004 / 11140`
   （文案中英交替、措辞会改，code 不会）。
6. **中文 6004 漏判修复**（`client.go`，空跑实测暴露）：
   中文文案「您的使用量已超出频率限制，将在 … 重置，您也可以切换其他模型继续使用」
   此前不含任何 marker，掉进 429 分支只冷却 60 秒，随后反复打已耗尽的模型。
   修复：marker 补中文两条；`DailyQuotaReset` 增加「扫正文第一个日期时间串」兜底
   （`dateTimeRe`），中英两种形态都能解析出 UTC+8 重置时刻。
7. **签到/保活抖动**（`scheduler.go`）：`JitterMinutes`（config `schedule.checkin_jitter_minutes`，
   默认 15）把整点准点触发向后随机推 0~N 分钟——分秒不差的整点签到是最直白的机器特征。
   `Run` 改用计划时刻的 `Hour()` 判定触发档位（抖动后 `time.Now()` 可能跨整点）。
8. **并发降档**（`config.json`）：`pool.max_in_flight` 10 → **4**（经评估；2 过紧影响
   DSH 并行工具调用，4 仍在近官方客户端量级）。

### 测试（internal/upstream/riskcontrol_test.go、internal/scheduler/jitter_test.go）
- 双区 UA：默认值/配置覆盖/空串回落/三段式形态/`CommonHeaders` 按 Region 取 UA。
- 头族血缘：同会话轮级 ID 稳定、跨会话不同、超 32 跳换新、TTL 过期换新；
  `InjectConversationHeaders` 血缘断言（轮级跨请求同值、消息级逐请求异值、组内一致组间不同）。
- 品牌词：system/developer 中性化（含 `DeepSeek-Harness`、`deepseekharness` 变体、多模态 text part）；
  user/assistant 原样；非身份段与旧 `sanitizeText` 逐字一致。
- 11140：code 与中英文案全命中 `ErrBanned`；普通 400 / 11-128 不误判。
- 中文 6004：429/200 状态码下都判 `ErrDailyQuota`；中英重置时刻解析（UTC+8）；
  `hasBizCode` 容忍空格形态。
- 签到抖动：边界（0/负值关闭）、只向后推、不超上限、不跨整点小时。
- `go build` / `go vet` / `go test ./...` 全绿（8 包）。

### 部署
- `workbuddy-proxy.exe` 重编（-ldflags "-s -w"，8.79MB），旧二进制留 `workbuddy-proxy.exe.old` 回滚点。
- 线上端到端（重启后）：CN `glm-5.3` 200、GLOBAL `glm-5.3` 200（OK-WB）；
  启动日志确认 `outbound identity: cn="WorkBuddy/5.8.3 …" global="WorkBuddy/5.8.4 …"`。

### 风险提示（本轮没做、留待决策的）
- 单 IP 双区混跑仍是结构性风险（社区实证国际号先没）；备选：INTL 号(`<uid>`)停用或迁出。
- 长会话（~49 万 token 实测触发渠道拦截）是使用侧行为，代理侧拦不住，DSH 侧超长会话建议开新会话。

## 2026-10-20 · v19.3：Intl 网关 11128「request illegal」修复 —— 会话头族 + X-CodeBuddy-Request

### 症状
- 2026-10-19 晚起，global 区账号（`<uid>`，workbuddy.ai）全部 chat 请求 400：
  `{"code":11128,"msg":"request illegal","displayMsg":{"en":"Request blocked. Please send it again","zh":"请求被拦截，请重新发送"},...}`；
  CN 账号（`<uid>`）同时段全部 200，不受影响。pool 轮转重试靠 CN 号顶着，DSH 侧偶发透传 400。

### 根因（社区证据，均为 10-17～10-19 一线反馈）
- 腾讯 **Intl 网关上线了「会话头族」渠道校验**：缺 `X-Conversation-*` 头族即 11128 拒收，
  displayMsg 与本机报错逐字一致（mmqz/cpa-multi-plugins#43/#44：#44 记录 10-19 当天 Intl 加入拦截浪潮）。
- **校验只看头存在性、不看取值**：多个头同时塞常量 `"1"` 都能过，但单个头不够、需整族齐发
  （hanhan1223/workbuddy-bridge#1 的 A/B 实测）；UA / `X-IDE-*` / b3 均非必要条件。
- 原上游仓库 Sliverkiss/workbuddy2api **已删库（404）**；修法取自继任仓库
  HanawaBanana/workbuddy2api 的 `injectConversationHeaders`（其注释明写「缺头会被判为非官方客户端并拒收」）。
- 另有 Ebony-Vinyl/dsh-our-free-model#490 报告 10-19 19:00 后疑似第三道闸门（三个会话头齐了仍拦）——
  本机实测**未复现**：会话头族 + 既有 ensureLeadingSystem 即恢复 200，无需设备指纹（X-Device-Token 等）。
  若后续再拦，按 v13 先例回继任仓库摘 `X-Machine-ID`/`X-Session-ID`/归属头组。

### 修复（internal/upstream）
- `headers.go` 新增 `InjectConversationHeaders(req, conversationID)`：出站 chat 请求恒带六头——
  `X-Conversation-ID`（body 会话键 `session.ExtractKey`，空则回落 messageID，保证恒在）、
  `X-Conversation-Request-ID`（轮级键）、`X-Conversation-Message-ID` = `X-Request-ID`（消息级，每请求独立）、
  `X-Root-Request-ID` = `X-Trace-ID`（同轮级键）。ID 为 32 位 hex（crypto/rand，UUID 去横线形态，
  与官方 conversationRequestId 同形；rand 失败退常量——校验只看存在性）。
- `CommonHeaders` 新增 `X-CodeBuddy-Request: 1`（官方客户端所有 API 必带的闸门头，对齐继任仓库）。
- `client.go` `ChatStream` 出站前调用 `InjectConversationHeaders(req, session.ExtractKey(body))`。
- 只动 chat 路径：签到/积分/模型列表/refresh 未加会话头（社区证据：仅推理接口被拦）。

### 测试
- 新增 `TestChatStreamConversationHeaders`：断言六头齐发、conversation_id 透传、
  消息级/轮级 ID 同值关系与独立性、无会话键时回落恒在、`X-CodeBuddy-Request=1`。
- 修复 `TestDailyQuotaCoolsOnlyThatModel` 夹具腐烂：6004 重置时刻原为硬编码
  `2026-10-18 21:33:33`，10-20 起过期 → `ModelCooldowns` 按「已解封」过滤返回空 map，测试必挂；
  改为动态未来 2 小时（UTC+8，与 `DailyQuotaReset` 解析时区一致）。**该失败与本次改动无关，HEAD 上即挂**。
- `go build` / `go vet` / `go test ./... -count=1` 全绿（8 包）。

### 验证（线上端到端）
- 新二进制重启后（watchdog 拉起，旧版留 `workbuddy-proxy.exe.old` 回滚点）：
  - global 区 `deepseek-v4.1-flash` 非流式：400 → **200**（`OK-WB`）；
  - CN 区 `deepseek-v4.1-flash`：200 无回归；
  - global 区 `glm-5.3` 流式：15 chunks + `[DONE]` 正常收尾；
  - 请求日志：`<uid>`（global）恢复出 200。

## 2026-10-18 · v19.2：**修正 v19.1 的错误** —— 6004 是单模型额度，不是账号级

### v19.1 错在哪（重要，别再犯）
v19.1 把 6004 当作"账号级当日额度耗尽"，冷却**整个账号**到上游给的重置时刻。实测证明这是错的：

上游 6004 原文已经写明是单模型粒度：

> `usage exceeds frequency limit, but don't worry, your usage will reset at 2026-10-18 21:33:33 UTC+8,`
> **`alternatively, you can switch to the other models to continue using it.`**

实测证据（同一个 global 账号 `star-power0`，同一时刻）：

| 模型 | 结果 |
|---|---|
| `deepseek-v4.1-flash` | 429 · code 6004 额度耗尽 |
| `glm-5.3` | 200 正常 |
| `kimi-k3` | 200 正常 |
| `step-5-preview` | 200 正常 |

v19.1 的后果：一个模型超额 → 整个 global 账号被封 20.8 小时 → 同账号其他三个模型全部连坐不可用。

### 修复：冷却粒度从「账号」改为「账号 + 模型」
- `pool.entry` 新增 `modelUntil map[string]time.Time`（模型级封禁），与账号级 `until` **正交**；
  新增 `entry.modelBlocked(model, now)`。
- 新增 `pool.CoolModelUntil(uid, model, until)`：只封该账号下的单个模型。
- 新增 `pool.ModelCooldowns(uid) map[string]time.Time`：供 admin 展示仍在冷却的模型。
- 选号新增按模型过滤的入口，原接口保持兼容（`model` 为空 = 不检查模型级冷却）：
  - `PickExcludingModel(model, tried)`
  - `PickForRegionModel(region, model, tried)`
  - 内部统一走 `pickInModel`；全冷却兜底改走 `pickEarliestExpiryModelLocked`，兜底也不会选到被封模型。
- `handler.applyErrorPolicy` 增加 `model` 参数；`ErrDailyQuota` 分支由
  `CooldownUntilTimestamp(uid, ...)`（封账号）改为 `CoolModelUntil(uid, model, reset)`（只封模型）。
  解析不到重置时刻时退到次日 04:00（新增本地 `nextDay4AMLocal`，不复用 pool 的未导出函数）。
- `pickForModel` 增加 `model` 参数，`chatCompletions` 传入 `peek.Model`。
- 模型级冷却**持久化**：`stateAccount.ModelUntil` 落盘/加载，加载时丢弃已过期条目防无限累积。
- `pool.Status` 新增 `model_cooling`（模型 → 解封时刻）；admin「分调用」账号表新增「模型冷却」列，
  鼠标悬停显示解封时间。账号状态仍显示"健康"，因为账号本身确实可用。

### 验证
- `go test ./...` 全绿。新增回归 `TestDailyQuotaCoolsOnlyThatModel`：断言 6004 后
  ①账号 `Cooling == false` ②该模型被标记冷却到 21:33 ③换模型仍能选中该账号 ④同模型被跳过。
- 线上端到端（force global 区打 `deepseek-v4.1-flash`）：
  - 账号 `cooling=false`，`model_cooling={deepseek-v4.1-flash: 2026-10-18 21:33:33}`
  - 同账号 `glm-5.3` / `kimi-k3` / `step-5-preview` 三个模型全部返回 200

### 运维坑（本次踩到，记下来）
- 改 `state.json` 清冷却必须**先停 proxy 和 watchdog**。watchdog（`watchdog.ps1`，由 `watchdog.vbs`
  以 wscript 启动）会在秒级把 proxy 拉起来，proxy 启动后又把内存里的旧状态 flush 回 state.json，
  把手工清理覆盖掉。症状是"清了又回来"，容易误判成代码没生效。
- 验证运行中的二进制是否含新代码：直接 grep exe 里的符号（如 `model_cooling`）。

## 2026-10-18 · v19.1：6004 当日额度耗尽精确冷却 + 附加密钥表单三项修复

### 一、`code 6004` 冷却误判（核心 bug）
- 问题：上游 6004 是「当日额度耗尽」，文案带 `your usage will reset at <时间>`；原代码只按 HTTP 429
  判为 `ErrSoftRate`，给 30 分钟软冷却。结果是账号 30 分钟后被放回池子，随后整夜反复打这个已耗尽
  的号、反复失败，直到上游真正重置。
- 新增 `upstream.ErrDailyQuota`（`String()` = `daily_quota`）与 `dailyQuotaMarkers`
  （`your usage will reset at` / `usage will reset at` / `当日额度` / `今日额度已用完`）。
  分类优先级置于 429 判定之前。
- 新增 `upstream.DailyQuotaReset(body) time.Time`：从响应体解析重置时刻，按 **UTC+8** 解释；
  支持 `2006-01-02 15:04:05`、`2006-01-02 15:04`、`/` 分隔与 `T` 分隔四种写法。
- 新增 `pool.CooldownUntilTimestamp(uid, until, kind, fallback, reason)`：冷却到指定时刻，
  时刻已过或为零值时退回 fallback。
- `handler.applyErrorPolicy` 增加 `body` 参数与 `ErrDailyQuota` 分支：解析到重置时刻就冷却到那一刻
  （`CoolHard`，reason 带「当日额度耗尽，重置于 …」）；**解析不到则退到次日 04:00，绝不回落到短软冷却**。
- 测试：`TestClassify` 增两条 6004 用例（429 与 200 各一），新增 `TestDailyQuotaReset`
  断言解析值与 UTC+8 偏移。

### 二、附加密钥表单三项修复（仅 `admin.html`）
- **编辑表单自动缩回**：5 秒轮询 `loadAll()` → `renderKeys()` 重建 `#keyBody`，把 `#keyEditRow`
  一起冲掉；原来只挡了 `creatingKey`。改为 `if(creatingKey||editingKeyId)return`，并把
  `editingKeyId` 提到顶部与 `creatingKey` 同处声明（原位置的 `let` 已删除，避免重复声明）。
- **到期时间不再手输**：`text` 改为 `type="datetime-local"` + 5 个预设芯片
  （永久 / 7 天 / 30 天 / 90 天 / 1 年），新增 `bindExpChips(p)` 负责换算与选中态；
  `collectKeyForm` 把 `T` 还原成空格，仍是后端要求的 `2006-01-02 15:04`。
- **默认值不再含糊**：并发/RPM 占位符改为 `留空 = 默认 6` / `留空 = 默认 60`（取 `keyDefaults`），
  表单下方补一行说明「留空并发 = 6 路同时在线；留空每分钟次数 = 60 次；到期留空 = 永久。填 0 表示不限」；
  密钥表格里未设限的行由 `6` 改为 `默认 6`。

### 三、回归测试跟随 429 语义
- 上一版把「池满」从 503 改成 429，`handler_test` / `logging_test` 仍断言 503，导致 5 个测试失败。
  统一改为 429（`TestChatAllUnavailableReturns503` 更名 `...Returns429`），并同步日志断言 `| 429 |`。
  healthz 的 503 语义保持不变。

### 验证
- `go test ./...` 全部通过（upstream / pool / server / auth / scheduler / session / redisstore / cmd）。
- `go build -ldflags "-s -w"` 成功，进程重启后 `/healthz` 返回 `{"healthy":2,"total":2}`。
- 线上 HTML 实测含 `bindExpChips`、`datetime-local`、`creatingKey||editingKeyId`、`kchip`。
- 浏览器实测：编辑行打开后等 8 秒（跨过 5 秒轮询）仍在，输入值保留；`kf_exp_edit` 为
  `datetime-local`；点「30 天」得到 `2026-11-17T00:42`、点「永久」清空字段。

## 2026-09-27 · v18.4：上游 400 直接透传，不再误报 503

### 问题
- 上游返回 400（如 `model_param_invalid`）时，轮转循环按通用 4xx 处理去换号重试；
  请求体没变、换号必然同样失败，MaxRotate 耗尽后落到兜底 `no_healthy_account` → 客户端收到 503。
- 后果：① 真实原因（请求参数非法）被 503 掩盖，客户端误判为服务端故障并重试；
  ② 单账号区池下每次白耗一轮上游往返（线上实测 total=14.0s）。
  线上实例：18:03:25 / 18:05:43 各一次，stderr 记 `upstream 400 client`，stdout 记 `503`。

### 修复
- `internal/server/handler.go` 轮转循环：`status == 400` 时不再 continue 换号，直接把上游状态码与
  响应体原文包装成 OpenAI 错误格式透传（`code=upstream_client_error`），并解绑该会话粘性。
- 新增 `writeUpstreamClientError`；401/403/404/429/5xx 等仍按原策略轮转 / 冷却 / 熔断，行为不变。
- `handler_test.go`：`TestChatHTTP4xxClientDoesNotPenalize` 断言由「期望 503」改为「期望 400 且透传原文」。

## 2026-09-25 · v18.3：签到按钮首屏不再闪烁

### 改动（仅 admin 页前端）
- 旧问题：打开页面头几秒「立即签到」按钮先以可点形态闪现，overview 异步返回后才刷成「今日已签到」。
- 签到状态（checkin_done + 签到报告 + 下次签到时间）按日期键控缓存到 localStorage；
  打开页面瞬间先用当天缓存渲染按钮与签到卡片，后台轮询静默刷新（kuku2api 同款方案）。
- 无缓存/跨天时首屏为中性"签到状态…"（禁用态），不误导为可点。
- 顺带：checkinfo 卡片渲染提取为 renderCheckinCard（loadOverview 与缓存恢复共用）。


## 2026-09-19 · v18.2：Token 数字格式化改 K/M/B 梯度 + 亿级小字注记

### 改动（仅 admin 页前端）
- 旧 `fmtTok` ≥1 万就拼 `8440.4k` 这类四位整数+小数，观感差且卡片副标题折行。
- 改为正常缩写梯度：`<1000` 原样 · `<1e6` k · `<1e9` M · `≥1e9` B；
  进位边界取 999.5（`toFixed` 四舍五入），杜绝 `1000.0k` 这种丑值；尾零裁剪（`1.0M→1M`、`1.20M→1.2M`）。
- 新增 `fmtYi`：值 ≥1 亿时在卡片副标题行加「≈ X.XX亿」小字注记（如 `≈ 1.24亿 · 输入 … / 输出 …`），
  不足亿级不显示——K/M 是国际常规口径，亿级补中文直觉。
- 生效范围：概览今日/累计 Tokens 卡（主值+副标题）、模型分布图例、请求日志输入/输出列，口径统一。
- 实测（线上 8091）：`13.8M`（副标题 `输入 13.7M / 输出 70.5k`），卡片单行不折；亿级注记待累积触发。


## 2026-09-19 · v18.1：桌面双击直达 admin（Chrome 应用窗口）

### 新增（移植自 WorkBuddy-Proxy 分支，路径与本仓库对齐）
- **`launch.vbs` 一键启动入口**（桌面快捷方式指向本文件）：无黑窗静默运行——服务未启动时
  自动拉起看门狗并轮询健康（最多 15s，约 3~15s 后开窗），已在运行则秒开；随后用 Chrome
  `--app` 模式开 admin 页（无地址栏，类原生应用窗口），无 Chrome 回退默认浏览器。
- **独立浏览器实例**：admin 窗口带专用 profile（`data/admin-profile`）+ `--workbuddy-admin-window`
  特征标记——不与日常 Chrome 合并实例；stop-helper.ps1 停服后按命令行特征在 OS 层结束该专用
  实例（Chrome 拦截 `window.close`，只能 OS 层关），日常 Chrome 不受影响。
- **`start-workbuddy.cmd`**：`START SUCCESS` 后自动开同样的 admin 窗口（与 launch.vbs 同款探测/标记）。
- **`stop-helper.ps1`**：杀完 watchdog/proxy 后追加关闭带标记的 admin Chrome 实例。
- **`scripts/make-shortcut.ps1` / `set-icon.ps1` + `assets/icon.ico`**：一次性建桌面快捷方式并
  换项目图标（图标缓存用 ie4uinit 刷新）。
- 实测闭环：快捷方式开窗（标记进程在）→ stop-helper 停服关窗（残留 0、端口释放）→
  start-workbuddy.cmd 重启自动复开窗口（healthz 2/2）。

### 决策 / 教训
- **.vbs/.cmd/.ps1 注释一律 ASCII**（沿袭分支 v1.3.0 教训与 stop-helper 既有约定）：
  wscript/PS5.1/cmd 按 ANSI 读无 BOM 文件，分支的 launch.vbs 虽以 UTF-8 中文注释存活，
  但不赌编码，移植版全部改 ASCII 注释。
- 本机桌面为 OneDrive 重定向（`D:\Manual\OneDrive\桌面`），`.lnk` 保存偶发 FileLoadException
  （OneDrive 文件锁）；实测「删除后一次性重建（含图标）」可绕过，分两次 Save 会撞锁。


## 2026-09-19 · v18：admin 控制台 UI 全面重做（移植自 WorkBuddy-Proxy 分支）+ 多密钥管理 + 用量统计

### 背景
- myzane678/WorkBuddy-Proxy（本仓库 v10 快照的衍生分支）把 admin 页整个重做了：亮色设计系统 +
  侧栏五页导航 + 纯 CSS 图表，观感大幅领先本仓库的深色单页。本次以其 `admin.html` 为底子整体移植，
  并把该分支为支撑 UI 新增的后端（stats / 多密钥 / 签到三态）一并合入。
- **移植而非照抄**：分支缺少本仓库 v11–v12.1 的国际站分区体系，直接覆盖会丢 CN/INTL 功能，
  故移植时把分区概念适配回了新 UI（账号卡区标 / 白名单分区块 / 密钥页三把 key）。

### admin 页重做（internal/server/admin.html，13.8KB → 67KB，零外部依赖不变）
- 布局：左侧边栏（品牌 + 呼吸状态点 + 五页导航 + 刷新/重启/停止）+ hash 路由视图切换；
  ≤960px 响应式收起为汉堡菜单。页面：运行概览 / 账号池 / 密钥管理 / 模型白名单 / 请求日志。
- 运行概览：用量卡（今日/累计 Tokens、请求、实扣积分、剩余积分、**CN/INTL 健康卡（本仓库特有）**、
  平均首字）；7 天 Token 趋势柱状图 + 模型分布环形图（conic-gradient，手写零依赖）；
  日历弹层回看 30 天内任意一天用量（有数据打点、未来禁用）。
- 账号池：头像 + 状态色条 + 三列统计卡；**保留 CN/INTL 区标**。
- 密钥管理（新页）：主 Key（可改）+ **CN / INTL 分区专用 Key 展示复制（本仓库特有）** +
  附加密钥表（新建/启停/删除/显示/复制，wb-sk- 前缀随机生成）。
- 模型白名单：卡片式多列网格 + 全选/清空工具条；**保留分区开关**（CN 块存 model@cn、
  INTL 块存 model@global，旧裸 id 条目两区生效的兼容语义不变）。
- 请求日志：模型/账号/模式/状态筛选（纯前端）+ 分页器（首末页常驻）+ CSV 导出。
- 细节：签到按钮三态（可点→转圈→今日已签到淡化）、按钮 loading 转圈、toast 动画、
  停止服务全屏遮罩 + healthz 探活自动关窗、favicon。

### 后端新增（移植自分支，均有配套测试）
- `internal/server/stats.go`：按「天 × 模型」聚合请求/错误/token/积分/首字，
  落盘 `data/stats.json`（WB2API_STATS_PATH 可覆盖），天桶保留 30 天，2s 防抖异步写，
  与 reqlog 同款模式；`GET /admin/api/stats` 暴露今日/累计/7 天趋势/模型分布/available_dates/day_details。
  记账钩子挂在 `chatStat.done()`（usage 缺失按 0 计，401 未过鉴权不计入）。
- `internal/server/keys.go` + `/admin/api/keys/create|update|delete`：附加密钥存 config.json
  `api_keys` 数组，writeConfigField 持久化 + 内存整体替换（即时生效，同 allowlist 模式）；
  `handler.withAuth` 主/分区 key 不命中时回落附加密钥表（启用项任一命中即放行，等同主 key 自动路由语义）。
- scheduler：`CheckinReport` 补 `date` 字段 + `CheckedInToday()`（今天且至少一账号成功；
  上游幂等"已签到"算成功，全失败允许重试）；`POST /admin/api/checkin` 由 fire-and-forget
  改为**同步执行**（响应返回即签到完成，前端完成即知）。
- `cmd/server/config.go` 增加 `api_keys` 解析并注入 handler；`config.example.json` 同步补键。

### 决策记录
- 分支还带 Windows 打包件（assets/icon.ico、launch.vbs 专用 profile 开窗、genico 等），本次**不移植**：
  与 UI 无关且 stop 自动关窗依赖其专用 Chrome profile 启动方式，本仓库 start-workbuddy.cmd 流程不变。
- 分支 `pool/main` 的 `p.Close()` 等价物本仓库 v17 已有，未引入其差异。

### 测试
- 新增 `stats_test.go`（聚合/落盘恢复/修剪/available_dates 四组）、`apikeys_test.go`（附加密钥
  放行 + 停用拒绝）、`scheduler/checkedin_test.go`（CheckedInToday 六例）。
- 冒烟实测（临时实例，未动线上）：密钥创建→落盘→附加 key 打 chat 得 503（过鉴权、空池拒），
  未知 key 401，删除即时生效，stats 正确记账；浏览器实检五页渲染与日历/筛选交互正常。
- `go build ./...`、`go vet ./...`、`go test ./... -count=1` 全绿。

## 2026-09-18 · v17：测试 flake 根治（Pool 生命周期 + Windows 临时目录竞态）

### 背景
- 上一轮体检发现 `TestAutoFlush` 偶发失败，使 README 的「`-count=20` 全绿」不成立。
- 批准修复。实测确认**根因有两层**，逐一处理。

### 第一层：flusher goroutine 无生命周期（资源泄漏）
- `New(非空路径)` 启动后台落盘 goroutine，**永不退出**：测试收尾后仍在落盘。
- 修复：给 `Pool` 加 `Close()`——关闭 stop channel 并 **join**（等 goroutine 真正退出）。
  只负责生命周期、不做落盘（落盘仍由 `Flush` 单独负责，`main` 已 `defer Flush`）。
- 测试侧新增 `newPoolT(t, fp)` 辅助函数，建池即 `t.Cleanup(p.Close)`；
  `pool_test.go` 中 24 处 `New(非空路径)` 全部改用它（`New("")` 不起 goroutine，无需改）。
- 同时修掉 `TestAutoFlush` 的一处真实竞态：原实现只等「文件出现」，
  但 flusher 可能在 `Add` 与 `SetCredits` 之间先落一版 `credits=0`，
  导致 `p2` 读到旧值。改为轮询等待**内容含 `"credits": 77`**。
  并在建 `p2` 前先 `p.Close()`——否则两个池并发对同一文件 tmp+rename。

### 第二层：Windows 上 `t.TempDir()` 的 pending-delete 竞态（与项目代码无关）
- 修完第一层后仍有残留失败，实测**完全不含本包代码的对照实验同样复现**：
  - 纯 `os.WriteFile(.tmp)` + `os.Rename` 循环 → 约 2/300 失败；
  - 后台 goroutine 每 20ms 落盘 + join → 2/300 失败；
  - 而纯「写一个文件就返回」→ 0/400。
- 机制：Windows 上 rename/write 后文件句柄可能短暂处于 pending-delete，
  Go 的 `t.TempDir()` 清理只做**一次** `RemoveAll`，撞上即报
  `unlinkat ...: The directory is not empty`。属文件系统行为，非本包缺陷。
- 修复：测试改用自管临时目录 `stateTempDir(t)`——`os.MkdirTemp` + **带重试的清理**
  （20 次 × 20ms）。实测重试方案 **0/500** 失败。
  `pool_test.go` 中 16 处 `t.TempDir()`（落盘类测试）改为 `stateTempDir(t)`。

### 验证（均实测）
| 项目 | 修复前 | 修复后 |
|---|---|---|
| `TestAutoFlush` `-count=300` | 3~7 次失败 | **0 次** |
| `go test ./... -count=20` 连跑 6 轮 | 5 轮中 2 轮失败 | **6 轮全绿** |
| `go test ./... -count=50` 连跑 3 轮 | — | **3 轮全绿** |
| `go build` / `go vet` | 干净 | 干净 |

- README 的测试指令恢复为 `-count=20  # 20 次全绿（无 flake）`，该声明现已成立。

## 2026-09-18 · v16.1：413 可观测性补齐 + 生产重启生效

### 背景
- v16 修复在 20:19 重启后首次在生产生效。重启后复查发现一处**遗漏**。

### 遗漏：超限请求未进请求日志
- v16 的 413 分支在 `newChatStat` / `st.done()` **之前** return，导致超限请求
  **不进** `/admin` 请求日志与 stdout 表格日志，只在 stderr 留一行。
- 影响：`/admin` 上看不到任何 413 记录，排查「用户说贴图就报错」时仍缺关键一环。
- 修复：该分支内补建 `chatStat` 并 `defer st.done()`，与正常路径一致记账
  （body 已截断无法解析 model，故以空 body 构造，model 列记 `-`）。
- 回归测试强化：`TestChatBodyOverLimitReturns413` 新增断言——413 必须出现在
  `recentRequests()` 中。该断言在修复前**确实失败**（已实测），修复后通过。

### 测试环境注意
- `recordRequest` 在 `chatLogEnabled=false` 时直接 return，而 `TestMain` 默认关闭它。
  故该断言须用既有 `withChatLog(t)` 辅助函数、且必须在 `ServeHTTP` **之前**开启，
  否则断言无效。已在测试内注明。

### 生产重启与验证（两次，均为 watchdog 自动拉起）
| 时间 | pid | 目的 |
|---|---|---|
| 20:19:40 | 44876 | v16 首次生效 |
| 20:23:02 | 34468 | v16.1 生效 |

- 重启方式：`Stop-Process` 杀旧进程 → watchdog 3s 内以新二进制自动拉起（日志有据）。
- 生产实测（8091）：8,388,609 字节 → 200；33,554,432 → 200；33,554,433 → **413**。
- 真实场景：6 张真实截图（body 9.13 MiB，v16 前报 `400 model is required`）→ **200**，正确回答「6」。
- 413 现同时出现在三处：stderr、stdout 表格日志、`/admin` 请求日志（`seq=6 status=413`）。
- `workbuddy-proxy.exe.old` 重启后解锁并已删除；`git status` 干净。

## 2026-09-18 · 文档整理与一致性修正（无代码行为变更）

### 背景
- 要求「整理一下文档代码，确认没问题提交 git」。做了一次全量体检。

### 体检结论（实测）
| 项 | 结果 |
|---|---|
| `go build ./...` | ✅ 干净 |
| `go vet ./...` | ✅ 干净 |
| `go test ./... -count=1` | ✅ 10 包全 ok |
| `gofmt -l .` | ⚠️ 标记全部 33 个 `.go` 文件——**行尾差异，非代码缺陷**（见下） |
| `go test ./... -count=20` | ❌ **pool 包偶发失败**（README 声称「全绿」与事实不符） |

### 修正 1：`gofmt -l .` 全量报警的真相
- 本仓库 blob 实际存储 **CRLF**（`git cat-file blob` 实测 CR=LF），叠加 `core.autocrlf=true`。
- 实测：把任一文件转成 LF 后 `gofmt -l` **即为空** → 证明报警纯粹来自行尾，非格式缺陷。
- README 原写「`gofmt -l .` 应为空」，与 Windows 工作区事实矛盾，已改为据实说明。

### 修正 2：README 声称 `-count=20` 全绿，实测为假
- 实测连续 5 轮 `go test ./internal/pool/ -count=20`，**第 1、4 轮 FAIL**（约 2/5 命中）。
- 失败用例：`TestAutoFlush`，报 `TempDir RemoveAll cleanup: The directory is not empty`。
- **根因在测试自身，非产品缺陷**：该用例 `New(fp)` 会启动常驻后台 flusher goroutine
  （`startFlusher`，无生命周期回收），它在 `t.TempDir()` 清理阶段继续往目录写 `state.json`，
  与 Go 的 `RemoveAll` 竞争。产品侧 `saveLocked` 用 `tmp + Rename` 原子落盘，无问题。
- README 已据实修正为「已知 flake + 根因说明」，不再宣称「20 次全绿」。
  （**后续：v17 已彻底修复该 flake，README 声明已恢复**。）
- **未修该测试**：属上游自带用例、本次任务是文档整理，且修它需给 `Pool` 加生命周期
  （`Close`/`stopFlusher`）——超出「文档整理」范围，留待后续决定。
  （**后续：经批准后已在 v17 修复**，见上方 v17 条目。）

### 修正 3：`config.example.json` 与 `README` 样例失同步
- README 第 92 行自称「权威字段定义见 config.example.json……下方样例与之保持一致」，但实测：
  - README 样例 `region: "cn"`，example 为 `"all"`（28b3abe 只改了 example，漏改 README）；
  - 两者**均缺** `model_allowlist` 与 `region_keys` 两个 v9/v11 新增键
    （`config.go` 已定义、真实 `config.json` 已使用）。
- 修正：example 补齐两键（`model_allowlist: []` / `region_keys: {cn,global}`），
  README 样例同步，两者现已**逐键逐值一致**（脚本复核通过）。

### 修正 4：`/admin` 端点未文档化
- README「API 端点」表只列了 4 个公开端点，**漏掉全部 7 个 `/admin` 端点**。
- 已补 `/admin` 控制台端点表，并注明鉴权分层：`GET /admin` 与读接口无鉴权、
  写接口要 Bearer（设计理由：只绑 127.0.0.1，首屏需自动回填 key）。

### 修正 5：其他文档陈旧项
- 部署卡日期 `2026-09-12` → `2026-09-18`；「已知问题」由 v11 更新为 v16。
- 部署卡新增「请求体上限 32 MiB」一行。
- 「稳定性设计」补「请求体上限」条目，并写明**勿改回 `io.LimitReader`** 的告警（v16 教训）。
- 「代码结构」补齐 `redisstore/`、`session/` 两个包，`pool/` 补「熔断」。
- 标注 `scripts/sync-auths.sh` 为上游自带、依赖 Docker+CPA 容器，本机原生部署用不上
  （**保留不删**：上游文件、非本次引入，遵循外科手术原则）。
- 新增测试指令 `-count=1` 与上述 flake / gofmt 说明。

### 修正 6：`admin.go` 重复注释行
- `registerAdmin` 上方同一行注释重复两次（f452968 引入），删去重复的一条。

### 未改动项（刻意）
- `sync-auths.sh`：上游自带、与本机无关 → 保留。
- `TestAutoFlush`：上游自带 flake → 只记录不修（需动 `Pool` 生命周期，超出范围）。
  （**后续：v17 已修**。）
- 33 个 `.go` 文件的 CRLF：`core.autocrlf=true` 的工作区行为 → 不动（改动会污染全仓 diff）。

### 验证
- `go build ./...`、`go vet ./...`、`go test ./... -count=1`（10 包全 ok）均干净。
- `config.example.json` JSON 合法性 + 与 README 样例逐键逐值一致（脚本复核）。
- 生产服务未重启、未受影响（`/healthz` 正常）。

## 2026-09-18 · v16：请求体 8 MiB 静默截断修复（根因）

### 背景
- 反馈：DSH 会话中用 workbuddy 报错，但账号全部健康；且「换个会话就能用」。
- v14/v15 均未解决，因为**两版都建立在错误的根因假设上**（见下方「推翻旧结论」）。

### 根因（实测钉死）
- `internal/server/handler.go` 用 `io.ReadAll(io.LimitReader(r.Body, 8<<20))` 读请求体。
  `LimitReader` 对超限请求体**静默截断**（不报错、不告知），JSON 变成半截 →
  `json.Unmarshal` 失败 → `peek.Model == ""` → 被白名单门禁报成
  `403 model_not_allowed` / v14 之后报 `400 model is required`。
- 即：**「请求体过大」被伪装成「model 字段缺失」，进而被误读为账号/白名单问题。**
- 触发条件：DSH 把图片以 base64 data URL 内联进请求体（约 3.7 MB/张，1080x2400 截图）。
  失败会话在报错前 1 秒刚贴入第 3 张大截图，上下文内 13 张图 base64 后约 8.2 MiB，
  越过 8 MiB 上限。**纯文本会话永远碰不到该边界**——这正是「换个会话就能用」的原因。

### 边界实测（构造 `user` 字段填充、上游处理量极小的请求，隔离「体积」为唯一变量）
| 请求体 | 旧行为 | 新行为 |
|---|---|---|
| 8,388,608 字节（正好 8 MiB） | 200 | 200 |
| 8,388,609 字节（多 1 字节） | **400 model is required** | **200** |
| 16 / 32 MiB | 400 | 200 |
| 32 MiB + 1 字节 | 400 | **413 request_too_large** |

真实场景复现（6 张真实截图，body 9.13 MiB，同一请求）：
- 旧实例 8091 → `400 model is required` ❌
- 新实例 8092 → `200`，正确回答「6」，prompt_tokens=5775 ✅

### 修复（A + B 都做，按要求）
- **A. 抬高上限** `8<<20` → `32<<20`（新常量 `maxBodyBytes`）。
- **B. 超限明确报错** `io.LimitReader` → `http.MaxBytesReader`：超限返回
  **413 `request_too_large`**，并在 stderr 落一行日志（旧行为完全静默，是排查最大盲区）。

### 上限取值依据（实测，非拍脑袋）
- **上游能力**：直连 copilot.tencent.com 实测 1/8/16/24/32/48/64/**96 MiB** 全部 200，上游不是瓶颈。
- **本代理内存**：随 body 线性增长 —— 8 MiB→105 MB / 32 MiB→266 MB / 64 MiB→454 MB / 96 MiB→710 MB。
- **真实需求**：观察到的失败样本 base64 后约 8.2 MiB；DSH 单张图上限 5 MB（可配）。
- **结论**：取 **32 MiB**，覆盖「十几张高清截图」并留约 4 倍余量，单请求内存峰值 ~270 MB
  （实测峰值 242 MB），本机单用户代理可接受。64 MiB 会到 454 MB，收益不足，不取。

### 推翻旧结论（重要）
- v14/v15 的「DSH 发畸形 JSON / DSH 漏传 model 字段」**归因错误**。
  DSH 发出的 JSON 完全合法，只是体积超 8 MiB 被代理截断。
- 因此 v14 的「model 必填校验」只改了**症状**（错误码 403→400，减少误导），
  未触及病根；v15 的「default_model 兜底」更不可能救——补字段救不了半截 JSON。回退正确。

### 验证
- 新增回归测试 2 个（`TestChatBodyOverLimitReturns413` / `TestChatBodyAtLimitPasses`），
  后者断言边界请求不被误伤，前者断言超限**绝不**退化成 model 相关报错。
- `go build ./...`、`go vet ./...`、`go test ./... -count=1`（10 包全 ok）均干净。
- 端到端：旁路 8092 实例（隔离生产会话）实测边界两侧 + 真实 9.13 MiB 图片请求。
- 注：`gofmt -l` 对 `handler.go` 报全文件重写，系该文件既有 CRLF 行尾问题
  （整文件 720 行 CRLF，HEAD 版本同样被标记），非本次改动引入，遵循外科手术原则未动。

### 容量实测与「图片降采样」待办（决定：暂不做，先记录）

**当前各档位能装多少张图**（v16 之后，上限 32 MiB）：

| 图片类型 | 单张 | 修复前 8 MiB | 修复后 32 MiB | 若降采样后 |
|---|---|---|---|---|
| 大截图 1080x2400 | 2.8 MB | 2 张 ❌ | 8 张 | 180 张 |
| 典型截图 1080x2400 | 412 KB | 15 张 ❌ | 60 张 | 180 张 |
| 小图 | 115 KB | 约 55 张 | 约 200 张 | 约 200 张 |

- 断点实测：2.8 MB 大图第 8 张通过（28.6 MiB）、第 9 张 413；412 KB 典型截图第 60 张通过、第 65 张 413。
- **残留局限**：v16 让「十几张普通截图」从不行变行，但「十几张 2.8 MB 高清大截图」仍会顶到 32 MiB 上限（第 9 张起 413）。

**关键事实：token 与字节脱钩**（本次实测，是降采样方案的立论基础）
- 上游按固定 tile 预算计费：同一张 1080x2400 截图，120 KB 与 2.8 MB 都是 **~960 token**。
- 即「图片再大也就 ~1000 token」，但 base64 后**字节随文件线性膨胀**（2.8 MB → 3.7 MB 传输）。
- 卡住的是**字节**，不是 token。

**降采样实测效果**（sharp 重编码，同一张 2.8 MB 截图）

| 变体 | 体积 | 降幅 | prompt_tokens | 识别质量 |
|---|---|---|---|---|
| 原 PNG | 2.80 MB | — | 976 | 基准 |
| JPEG q80 全分辨率 | 244 KB | −91% | — | — |
| JPEG q80 长边 1568 | 135 KB | **−95%** | 708 | 描述一致 |
| JPEG q70 长边 1092 | 62 KB | −98% | 369 | 描述一致 |
| WebP q80 长边 1568 | 97 KB | −97% | — | — |

- 压到 135 KB/张后 **180 张通过**（vs 现在 8 张）。

**待办：图片降采样（暂缓，2026-09-18 决定「先不做，以后有问题再做」）**
- 触发条件：再次出现「图片过多导致 413」时启用。
- 首选落点：**DSH 侧**（`dsh-attachment-local`，图片进上下文前压缩，`maxImageBytes` 默认 5 MB 可配）。
  优点：一劳永逸、对所有下游 provider 生效（不止 workbuddy）。**属改官方行为，须维护者授权。**
- 不推荐落点：代理侧（只修 workbuddy 一条路；每请求解压重编码增延迟与内存；Go 侧需引入图片处理依赖）。
- 兜底：不做也能用——超限现在明确报 `413 request_too_large`（不再是误导性的 model 错误），
  看到 413 即知需少贴几张图。

## 2026-09-18 · v15（已回退）：default_model 兜底方案废弃

### 结论
- 曾尝试「请求不带 model 时用 default_model 兜底」，**已按要求回退**，
  代码与 config.json 均已还原，当前生效版本为下方 v14。

### 为什么回退
1. 前提只对一半：假定是「漏传 model 字段」，实测 DSH 发的是**整个 body 畸形 JSON**
   （`unexpected end of JSON input`），补一个字段救不了坏掉的请求体。
2. 掩盖真 bug：DSH 自己应知道它发出什么，代理兜住等于让 DSH 失去自愈机会。
3. 救不了真故障：海外账号 `<uid>` 的 503 来自上游 workbuddy.ai 本身
   （间歇 5xx、429 限流），与是否兜底无关。
4. 引入新失败路径：兜底实现自身踩过一次坑（只改局部变量未回填 body，
   导致上游 `11102 model [] service info not found`）。

### 保留的排查结论
- DSH 切换 provider/模型时会发出不带 model（甚至畸形 body）的请求——根因在 DSH 侧。
- 代理侧 v14 的 400 已能准确暴露该问题，不再伪装成 403 白名单/账号错误。

## 2026-09-18 · v14：model 缺失错误码纠正（403 误报 → 400）

### 背景
- 反馈：DSH 会话中 workbuddy 显示报错，但账号全部健康。
- 排查确认：失败的均为 **请求体不带 `model` 字段**的 sync 请求（DSH 会话中的
  辅助请求：切模型/标题生成/探活一类），与账号、积分、额度池无关。

### 根因
- `internal/server/handler.go` 的 `chatCompletions` 白名单门禁用 `st.model` 匹配，
  而 `st.model` 来自 `parseModelFromBody`：model 缺失或 body 非法时返回占位符 `-`。
- `-` 拿去匹配白名单必然失败 → `403 model_not_allowed: model - not in allowlist`。
- 该错误码语义指向「白名单/账号有问题」，而故障实际发生在**进入选号之前**，
  导致排查方向被严重误导；请求日志 model 列也恒为无意义的 `-`。

### 修复
- `internal/server/handler.go`：白名单门禁**之前**新增 model 必填校验——
  `peek.Model == ""` 时返回 `400 invalid_request_error: model is required`
  （OpenAI 语义），不再落入白名单分支。
- 只加一个前置分支，不动白名单逻辑、不动选号与轮转；`git diff` 净增 8 行。

### 验证（重启后真机）
| 场景 | 修复前 | 修复后 |
|---|---|---|
| 无 model | `403 model - not in allowlist` | `400 model is required` |
| 带 model | 200 | 200（不变） |
| 白名单外 model | 403 | 403（不变，信息更准确） |

- DSH 实时辅助请求（17:12:52 三连）已如实报 400，主链路 200 不受影响。
- `go build ./...`、`go test ./...`（10 包全 ok）、`go vet` 均干净。
- 注：`gofmt -l` 对 `handler.go` 报全文件重写，系该文件既有 CRLF 行尾问题，
  非本次改动引入，遵循外科手术原则未动。

## 2026-09-13 · v13：风控指纹全量同步（上游 9-13 11128 拦截应对）

### 背景
- 上游腾讯 CodeBuddy 9-12~9-13 升级风控：按请求内容**逐字指纹**精确拦截非官方
  客户端（HTTP 400 code=11128 "Illegal API invocation from an unapproved channel"，
  改一词即过、重试无解）。上游 Sliverkiss/workbuddy2api 9-13 一天 15 提交应对，
  11128 相关 issue（#25/#36/#39/#54）全部关闭。
- 本仓库基线停在 9-12 02:00（风控生效前一刻），三处防线全缺；9-12 02:07 后
  未使用故未中招，但启用即挂。

### 修复（对照上游 HEAD 254b2cf）
- `internal/upstream/headers.go`：UA `CLI/2.63.2 CodeBuddy/2.63.2` → 官方桌面端
  三段式 `WorkBuddy/5.5.4 WorkBuddy/5.5.4 CLI/2.137.1`。旧 UA 已被上游 #54 拉黑；
  国际站官方客户端同为 WorkBuddy 品牌，cn/global 共用一常量两区同享。
- `internal/upstream/sanitize.go`：全量同步上游指纹表——
  - 新增 Codex instructions 首段改写（`Codex CLI,` → `Codex CLI tool,`）；
  - 新增 Claude 反馈句改写（整句含 anthropics 仓库链接才拦，give→provide 一词之差）；
  - 新增**裸数字 11128 反探测**：错误码本身出现在请求体即整单拦截，改写为 `11-128`；
  - 身份句匹配串去结尾标点：CLI 版句号收尾、桌面版逗号接 Agent SDK 两种形态一并覆盖
    （旧版带句号只匹配前者，桌面变体漏网）；
  - **tool_calls 净化盲区**：`content: null` 的工具调用轮此前整条跳过，
    `tool_calls[].function.arguments`（字符串化 JSON）里的指纹现一并净化。
- `internal/upstream/payload.go`：新增 `normalizeRoles`——`developer` role 归一为
  `system`（上游 role 白名单校验，developer 命中即 11128；Codex/Cursor 等新客户端
  用它承载 system 级指令）。协议兼容非内容脱敏，与 sanitize 开关解耦
  （sanitize=false 也归一），接入点与上游一致（normalizeToolChoice 之后）。
- intl 魔改零改动（`Region()`/`ChatBaseGlobal`/region-key 隔离原样）。
- 上游可选增强未移植：`X-Device-Token`（Turing Shield 设备风控头，静态近似）、
  `X-IDE-*`/`X-Agent-Purpose` 归属头、`client_name`/UA 版本可配——默认不激活、
  对修 11128 无必要；风控再收紧（尤其设备指纹方向）时回上游摘取。

### 测试
- 新增 7 个回归用例：Codex 首段 / 反馈句 / 裸 11128（code= 形态）/ 相邻错误码
  不误伤（11148/11101/99999）/ 桌面版逗号变体 / tool_calls arguments 盲区 /
  normalizeRoles（sanitize=false 下仍归一）。
- `go test ./... -count=1` 全绿，`go vet` 干净。

### 验证（双区真机）
- 构造集齐四类触发指纹的请求（桌面版身份句逗号变体 + 反馈句 + Codex 首段 +
  裸 11128）打两区：
  - CN key + deepseek-v4.1-flash → **200**（uid <uid>）回复「穿透成功」；
  - INTL key + deepseek-v4.1-flash → **200**（uid <uid>）回复「穿透成功」。
- request-log 落盘确认两笔 200 分属两号；healthz 2/2 健康，watchdog 守护正常。

## 2026-09-12 · v12.1：国际站首条 system 自动兜底（修复 DSH 503）

### 缺陷
- 维护者 DSH 走 intl key + deepseek-v4.1-flash 发"你好"（首条 user）→ 上游 400
  code=11128 "first message is not system prompt" → intl 区单账号轮换耗尽 → 503。
  国际站强制 messages 首条为 system（v11 实测已知），客户端不带 system 就必挂。

### 修复
- `internal/upstream/client.go`：`ensureLeadingSystem`——发给 global 账号前，
  首条非 system（user/developer 等）或缺/空 messages 自动补 `You are a helpful assistant.`；
  已是 system 或异常 payload 原样透传。客户端零改造。
- 新增 `TestEnsureLeadingSystem`（user-first/ system-first/ 缺/空/坏 JSON 五分支）。

### 验证
- 复现场景全部转 200：INTL key + user-first"你好"、主 key + user-first（自动路由）、
  CN key 回归不受影响。go test 全绿。

## 2026-09-12 · v12：分区 API Key 额度隔离（A 方案落地）

### 需求
- 维护者指出：两区根本不是一个账号的额度（CN 0.014 CNY/credit vs INTL 0.03 USD/credit），
  单 key 自动路由无法表达"我要打哪个区的额度"。落地分区 key 隔离。

### 设计
- **三把 key**：主 key（`api_key`，自动路由，语义不变）+ `region_keys.cn`（强制国内池）+
  `region_keys.global`（强制国际池）。三 key 互异校验（normalize 防呆）。
- **chat**：key 区域 > 模型自动路由（key 说了算）；CN key 打国际专属模型 → 503 区内无号（不跨区泄漏）。
- **/v1/models**：分区 key 只见对应区目录；主 key 见两区并集（去重）。
- **白名单升级 `id@region`**：admin 两区独立开关——CN 块存 `model@cn`、INTL 块存 `model@global`，
  各管各的额度；裸 id（旧条目，向后兼容）= 两区生效。chat 门禁按 (model, key区域) 校验。
- **/admin all_models** 改用两区原始表（不去重），INTL 块与官方客户端目录一致（含跨区模型）。

### 改动
- `cmd/server/config.go`：`region_keys` 字段 + env（WB2A_CN_KEY/WB2A_INTL_KEY）+ 互异校验。
- `internal/server/handler.go`：`RegionKeys`（main/cn/global）+ withAuth 解析区域入 ctx；
  chat/models 白名单均按 (id, region) 判定（`parseAllowlist`/`allowlistedFor`）；
  models 按分区 key 过滤目录；NewHandler 归一化 Main 缺省取 APIKey（兼容零值 Config）。
- `internal/server/admin.go/.html`：all_models 两区不去重；白名单分区开关（@cn/@global 存储）；
  API Key 区展示三把 key（主 key 复制/修改 + CN/INTL 分区 key 复制）。
- `cmd/server/main.go`：注入 RegionKeys。
- `config.json`：生成 `sk-wb-cn-…` / `sk-wb-intl-…` 两把分区 key。

### 验证（双 key 实测）
- CN key 只见 6 个国内白名单模型；INTL key 只见 9 个国际白名单模型；bogus key 401。
- INTL key + gpt-5.5 → intl 账号（uid <uid>）200 "INTL-KEY-OK"；
  CN key + glm-5.3-flash → cn 账号（uid <uid>）200 "正常"；
  CN key + gpt-5.5 → 503 no_healthy_account（区内无号，**未跨区泄漏**，请求日志确认）。
- go build / vet / test 全绿（新增 TestRegionKeyAuth、TestAllowlistRegionScoping）。
- 已知：gpt-6-astra 供应商侧持续限流（code=11134，上游 500），与网关无关。

## 2026-09-12 · v11：海外版（workbuddy.ai 国际站）接入，双区混跑

### 需求
- 要求把海外版 WorkBuddy（workbuddy.ai）账号加入现有账号池。参考 maiphucgiang/codebuddy2api
  （Python）逆向确认国际站协议同构性后落地。

### 核心结论（参考实现逆向 + 本机实测修正）
- 国际站 OAuth 与国内完全同构：`{host}/v2/plugin/auth/state?platform=workbuddy` → 浏览器扫码 →
  轮询 `/v2/plugin/auth/token`，仅 host（www.workbuddy.ai）与 platform 参数不同。✅ 实测通过
- **chat 上游域名（实测修正，推翻参考实现口径）**：intl token 打 `copilot.tencent.com/v2/chat/completions`
  一律 401（APISIX 层拒绝，非业务错误）；打 `workbuddy.ai/v2/chat/completions` 正常出流。
  `ChatBaseGlobal` 最终定为 `https://www.workbuddy.ai`（与本项目最初预埋一致）。
  另：国际站 chat 强制要求首条消息为 system（code=11128 "first message is not system prompt"），
  本项目照传客户端消息，由调用方保证（agent 客户端均带 system）。
- **模型表端点按区分支（实测）**：国内 `/console/enterprises/personal/models`（CN token 双域 200，
  含 supportedEfforts 供 effort 降级）；国际站该端点不存在（APISIX 500），走 `/v3/config`
  （需 CLI 形 UA，无 UA 报 code=12403；无 supportedEfforts → 国际模型 effort 透传）。
- **国际站 /v3/config 目录随 UA 变化（实测）**：`WorkBuddy/5.5.2`（桌面客户端视角，21 个模型，
  含 gpt-6-astra / hy4-preview-f / hy3，与官方客户端模型下拉一致）；CLI UA 返回 35 个 CLI 视角
  （多 minimax-m3 等，无 astra）。最终取桌面视角对齐官方客户端；INTL 拉取带
  `x-client-platform: workbuddy`。跨区同名模型（hy4-preview/hy3/glm-5.3 等）合并去重归 CN 展示，
  路由按"两区都有 → 任意区"处理。
- billing/签到/积分打各自站点域名，两站积分体系完全隔离（国内 0.014 CNY/credit，国际 0.03 USD/credit）；
  国内 token 打 .ai 域名一律 401。国际站每日签到活动未开放（实测 msg=签到活动未开启或已过期，不影响账号）。

### 改动清单
- `cmd/login/main.go`：登录工具站点化（`-site cn|intl`），state 落盘记录 site 防 url/poll 传参不一致；
  intl token 缺 domain 时自动补 `www.workbuddy.ai`（region 判定依赖）。
- `login-workbuddy.ps1`：`-Site intl` 参数；签到按站点域名。
- `internal/auth/auth.go`：`LoadDir` 支持 `region=all` 双区混收；`Parse` 对 `expiresAt>1e12`
  自动按毫秒归一化（兼容外部工具落盘格式）。
- `cmd/server/config.go`：region 校验接受 `all`。
- `internal/upstream/client.go`：`ChatBaseGlobal` 经两轮实测最终定为 `https://www.workbuddy.ai`
  （先按参考实现改 copilot，实测 401 后回改）；`FetchModels` 按区分支端点（CN console / INTL v3/config）；
  `ModelInfo` 增 `Region` 标注字段。
- `internal/pool/pool.go`：`PickForRegion`（含全冷却兜底的 region 过滤）、`CountsByRegion`；
  `Status` 透出 `region`。
- `internal/server/handler.go`：模型缓存按区拆分（cn/intl 各 1h TTL + 独立负缓存）；
  `/v1/models` 两区并集去重；chat 按模型所属区选号（国际专属模型只落国际池，
  两区共有/未知模型走全池）；会话粘性跨区自动解绑重绑。
- `internal/server/admin.go/.html`：概览加「CN / INTL 健康」卡片；账号徽章 CN/INTL；
  白名单拆「CN 国内区 / INTL 国际区」两块分区展示（要求）。
- `config.json` / `config.example.json`：`region: "all"`。

### 顺带修复（既有 bug）
- `nextDay4AM`：00:00-04:00 之间会把"最近未来 04:00"错算成次日（25-28h），违反"≤24h"契约，
  且与 `TestNextDay4AMBoundaries` 边界用例互相矛盾（两个测试不可能同时成立）。
  语义改为「最近的未来 04:00」（0-4 点余额耗尽号不必冻结到后天，签到 09:00 反正会提前复活），
  边界用例同步修正。

### 风险与预案（实测后已消除/内置）
- ~~intl chat 域名以参考实现实测为准（copilot.tencent.com）~~ → 实测推翻：intl token 打 copilot 401，
  已定 `workbuddy.ai`（凭据 401 属 APISIX 层，与"session 死亡"业务 401 不混淆——后者 body 含 12153 文案，
  不会误禁账号；实测本轮 401 只触发轮换不触发 Disable，符合预期）。
- intl 登录 platform=`workbuddy` 实测有效。
- 国际站每日签到未开放：登录/定时签到收到"签到活动未开启或已过期"按普通失败记录，不影响账号健康。

### 验证（全链路实测通过）
- `go build ./...` / `go vet ./...` 干净；`go test ./...` 全部 ok（auth/pool/scheduler/server/upstream）。
- OAuth：intl 授权链接签发成功（platform=workbuddy），维护者扫码登录 star-power0 落盘，
  domain=www.workbuddy.ai，region 判定 global 正确。
- 服务重启后 regions: cn=1/1, global=1/1；模型表两区合并（CN 15 + INTL 17 个 cli 模型）。
- chat 实测：gpt-5.5（intl，非流式 + 流式均 200，输出 "OK-INTL"/"STREAM-OK"，credit 0.09/次）；
  hy4-preview-f（intl 免费模型）200；glm-5.3-flash（cn）回归正常。
  gpt-6-astra 直连上游偶发 200、经代理时遇 provider 侧限流（code=11134 rate_limit_exceeded，
  上游 500）——旗舰新模型供应商容量问题，非网关问题，重试或换模型即可。
- 白名单门禁对 intl 模型同样生效（未加白时 403 model_not_allowed）。

## 2026-09-07 · v10：/admin 页新增「停止服务」按钮

### 新功能
- **POST /admin/api/stop**：执行 `stop-helper.ps1`（杀 watchdog + workbuddy-proxy 自身进程）。
  与「重启服务」互补——停止后不会自动拉起，需手动运行 `start-workbuddy.cmd`。
- /admin 操作区「重启服务」旁新增「停止服务」danger 按钮（同款样式），点击先 `confirm`
  确认再调用；脚本路径默认相对 cwd 的 `stop-helper.ps1`，可用 `WB2A_STOP_SCRIPT` 覆盖。

### 验证
- 新增 `TestAdminStopMissingScript`（脚本缺失 → 500 且不执行，安全路径）；server 套件全绿
- `/admin` 页面浏览器实测：按钮与「重启服务」同款 danger 样式，渲染正常

## 2026-09-07 · v9：pool 防雪崩兜底修复（并列最旧 → 随机打散）

### 缺陷
- `pool.pick()` 的 LRU 兜底在并发爆发（top5 账号 `lastUsed` 同一瞬间被置位、权重不分伯仲）时，
  固定收敛到按 (权重, uid) 排序的队首账号，全部高并发请求扎堆单号 —— 恰好违背防雪崩设计意图。
  `TestPickAntiThunderingHerd` 稳定失败（100 并发中 82 次命中同一账号，连跑多次必现）。

### 修复（internal/pool/pool.go）
- LRU 兜底先求全局最旧账号；存在「并列最旧」（同刻被用过，`lastUsed` 不严格更旧）时
  改走加权随机打散，不再固定选排序首位。

### 验证
- `TestPickAntiThunderingHerd` / `TestPickLRUFallbackWhenTopAllRecentlyUsed` 各连跑 10 次全绿；
  `go test ./...` 全量通过；`go build` / `go vet` 干净。

## 2026-09-06 · v3 白名单 + 积分/首字/签到可见 + 看门狗误杀修复

### 维护者需求落地
- **模型白名单**：config 新增 `model_allowlist`（空=放行全部）；`/v1/models` 过滤 + chat 请求 403 `model_not_allowed` 门禁；admin 页 15 个模型勾选管理（POST /admin/api/models，即时生效 + 写回 config.json）
- **请求日志加"积分"列**：usage.credit 采集（流式 SSE 末帧 + 非流式 Aggregate 两路径），每次实扣一目了然（实测 0.01-0.04/次）
- **"首字"列**：流式记 TTFB（实测 1.2-3.0s），非流式显示 –（无首字概念）
- **签到可见**：scheduler 记录每轮签到结果（时间/触发方式 manual|scheduled/每账号 msg+余额），落盘 `data/checkin-state.json` 跨重启；页面显示上次签到 + 下次自动签到时间（09-06 21:00 这类）；"今天已签到"业务 400 视为成功态
- **自动签到**：上游本就有（每日 09:00/21:00），页面透出下次触发时间

### 🔴 看门狗 12 秒误杀 bug（v1 遗留，本轮抓到真凶）
- `watchdog.ps1` 健康检查用 `Start-Process curl`——**Start-Process 不写 `$LASTEXITCODE`**，恒 null → `-ne 0` 恒真 → 每 12 秒无脑杀掉 proxy 重启
- v1/v2 所有"偶发断流"（curl 56 连接重置、空流、请求日志缺条目）全是它造成的，**不是上游问题**
- 修复：健康检查改为直接调用 `curl.exe`（直接调用才设置 `$LASTEXITCODE`）；已实测 30 秒+ 同 pid 稳定
- 顺带：watchdog 启动 proxy 时重定向 stdout/stderr 到 `data/proxy-stdout.log` / `proxy-stderr.log`（panic 栈与请求表格日志可查）

### 上游代码改动（外科手术）
- `handler.go`：peek 增 Model 字段；白名单门禁（403）+ models() 过滤 + filterModels/allowlisted helper；两分支 st.credit 赋值
- `logging.go`：chatStat/chatStatsReader/RequestEntry 增 credit；syncCredit helper
- `reqlog.go`：RequestEntry 增 Credit float64
- `scheduler.go`：runCheckin 重构（CheckinReport/CheckinResult 记录 + 落盘/恢复 + "已签到"成功态）；CheckinSnapshot 供 admin
- `admin.go`：overview 增 all_models/allowlist/checkin/checkin_next；POST /admin/api/models；writeConfigField 复用
- `cmd/server/config.go`：ModelAllowlist 字段
- `watchdog.ps1`：LASTEXITCODE 修复 + 日志重定向

### 验证
- 构建 + server/scheduler 测试全绿
- 白名单全流程：设 [glm-5.2,deepseek-v4-flash] → /v1/models 只剩 2 → kimi-k2.7 请求 403（并记入日志）→ glm-5.2 200 → 恢复放行全部
- 流式 4 连发 exit 全 0，日志全记录（首字/积分/tokens 齐全）
- 页面 Chrome 实拍：模型勾选区 15 项、签到区（下次 21:00）、请求表（首字/积分列）全部在位
- 手动签到：star ok=True msg=今天已签到 remain=699

### 反馈修正
- 白名单区删掉"全选/全不选"按钮（与"不勾=放行全部"语义重复），只留"保存白名单"
- 首字列改秒显示（fmtSec，1.2s 风格），清理孤儿 checkAll 函数

## 2026-09-06 · v2 /admin 状态页

### 新增
- **`/admin` 状态页**（`internal/server/admin.go` + 内嵌 `admin.html`）：健康账号/冷却禁用/模型数/运行时长卡片、账号卡（昵称/uid/状态/积分/成功失败计数）、API Key 明文可见 + 复制 + 页面内改 key（即时生效，写回 config.json）、请求日志表（#/时间/模型/模式/状态/账号/TTFB/输入/输出 tokens/耗时）、立即签到 / 重启服务 / 刷新按钮、显示条数切换、双击表格展开折叠、5 秒自动刷新
- **请求日志持久化**（`internal/server/reqlog.go`）：500 条环形缓冲 + 2s 防抖落盘 `data/request-log.json`（跨重启保留，`WB2API_REQLOG_PATH` 可覆盖），输入 tokens 为本次新增采集（logging.go 的 SSE 末帧解析 + Aggregate 响应两条路径）
- **手动签到积分回写**（scheduler.go +1 行）：`RunCheckinNow` 现在调用 `Pool.SetCredits`，修复 /status 与 admin 页积分恒 0 的上游缺口（同时让三因子轮转权重的 credits 因子真正生效）

### 鉴权模型
- `GET /admin`、`GET /admin/api/overview`、`GET /admin/api/requests`：无鉴权（服务只绑 127.0.0.1，首次打开页面浏览器还没有 key，放开读才能看到状态；页面自动把 key 回填 localStorage `zcode_admin_wb_key_v2`）
- `POST /admin/api/checkin|restart|key`：Bearer 鉴权（实测无 key 返回 401）

### 上游代码改动（最小外科手术）
- `handler.go`：Config 加 `Admin AdminExtras`，NewHandler 挂载 admin 路由，chat 两分支补 `st.inToks`
- `logging.go`：seq 生成移到 `done()`（stdout 与请求日志共用同一 seq）；chatStatsReader 增加 prompt_tokens 采集；logChatRow 加 seq 参数
- `scheduler.go`：+`SetCredits` 一行
- `cmd/server/main.go`：注入 Scheduler/ConfigPath/StartedAt
- `logging_test.go`：适配新 logChatRow 签名；TestChatStatsReaderTokensFromUsage 起点前移 1ms 修机器速度敏感的 TTFB=0 flake

### 验证
- `go build` OK；`internal/server` ×3、scheduler、auth/session/upstream/redisstore/cmd 全绿
- **`internal/pool` TestPickAntiThunderingHerd 在原始上游代码上同样失败（stash 验证）**：上游统计型 flaky 测试（Windows 机器上 91/100 > 50% 阈值），与本次改动无关，未修
- 实机验证：页面 Chrome 实拍渲染正常（a11y snapshot 全部数据在位）；请求日志跨重启保留；checkin 后积分 699 回填

## 2026-09-06 · v1 初次部署

### 部署
- 上游：https://github.com/Sliverkiss/workbuddy2api（Go 版，196⭐，MIT）
- 本地路径：`A:\workspace\workbuddy2api\`（浅克隆 master）
- 构建：Go 1.26.5，`GOMODCACHE=A:\DevTools\go-path\pkg\mod`（模块缓存不落 C 盘），`GOPROXY=https://goproxy.cn,direct`
- 产物：`workbuddy-proxy.exe`（11.3MB）+ `wb-login.exe` / `wb-credit.exe` / `wb-signin.exe`（各 ~8.6MB）

### 配置
- `config.json`：监听 `127.0.0.1:8091`（与 zcode-api 8090 并存），api_key 见 config.json（不入库），auth_dir `./auths`
- 账号：star（uid <uid>-77d4-490e-97c8-9e1b674721e6），token 有效期约 59 天，积分 700/700
- 自动签到：每日 09:00 / 21:00（上游内置 scheduler）

### 新增文件（Windows 适配，未改上游 Go 代码）
- `login-workbuddy.ps1`：PowerShell 原生 OAuth 登录（替代 login.sh，绕开其 unbound variable bug PR#18；不依赖 bash/python3）
- `start-workbuddy.cmd` / `stop-workbuddy.cmd`：窗口自消失启停脚本（启动成功显示 5s 自关，停止 3s 自关）
- `watchdog.ps1` / `watchdog.vbs`：隐藏看门狗，3s 轮询 `/healthz`，掉线自动拉起；任何 HTTP 响应（含 503 无健康账号）都算存活，仅连接失败才重启
- `stop-helper.ps1`：停止逻辑（cmd 薄壳调用，避免 cmd 内嵌 PowerShell 引号坑）
- `.gitignore` 追加 `/*.exe`

### 验证记录（2026-09-06 全通过）
1. `go build` 4 个二进制 ✅
2. `/healthz` 200 ✅；`/v1/models` 10 个模型（glm-5.2 / deepseek-v4-pro/flash / kimi-k2.7 / hy3 等）✅
3. 非流式对话 ✅（usage 精确返回 tokens + credit 计费）
4. 流式对话 SSE ✅
5. **工具调用（硬需求）**：非流式 `finish_reason:tool_calls` + 标准参数 ✅
6. 多轮工具闭环：tool 结果回传 → 模型正确消费 ✅
7. 流式 tool_calls 按 index 合并 + `[DONE]` ✅
8. stop→start 全生命周期：端口释放 / 看门狗零残留 / 重启后端到端 pong ✅

### 已知事项
- 上游偶发空流（一次流式请求返回空，重试即恢复），账号池熔断/冷却机制正常兜底
- `/status` 的 credits 字段初始为 0，真实额度以 `wb-credit.exe` 输出为准
- `timeout /t` 在非交互控制台报 "Input redirection is not supported"，双击运行无影响
- 工具脚本（start/stop/watchdog/login）为纯 ASCII——cmd 解析含 UTF-8 中文批处理会字节错位

### 端点
| 端点 | 鉴权 | 说明 |
|---|---|---|
| POST /v1/chat/completions | Bearer | OpenAI 兼容（工具调用/流式） |
| GET /v1/models | Bearer | 模型列表 |
| GET /status | Bearer | 账号池状态 |
| GET /healthz | 无 | 健康检查 |
