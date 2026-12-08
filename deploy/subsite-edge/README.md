# 分站 Cloudflare Worker 入口

首发仅接受单层租户子域名，例如 tenant.mapleai.dev，上游固定为 https://mapleai.dev。外部 custom hostname 不在本批；没有启用 Cloudflare for SaaS、计费或域名注册操作。

Worker 从请求 URL 取原始 tenant hostname，清除客户端的全部 X-Subsite-*、Host、Forwarded、X-Forwarded-Host、X-Original-Host，再写入唯一 X-Subsite-Host 和私密 X-Subsite-Edge-Secret。method、path、query、body、Authorization、Cookie、Origin 和 WebSocket Upgrade 保留。响应直接返回，SSE 不缓冲，WebSocket 不在 Worker 内 accept 或重建。上游 fetch 禁用共享缓存、自动 redirect 和重试。

入口配置、hostname 或连接异常仅返回 no-store 的通用 503；没有异常日志或诊断输出。上游实际的应用回执（含 4xx/5xx）与 redirect 原样交还调用者。已经开始的流仍由原流处理取消和异常，不重新提交请求。

## 配置

wrangler.json 不含 secret，且 routes 为空、workers.dev 与 preview URL 均关闭。发布本身不会绑定公开 route。

- SUBSITE_EDGE_SECRET：在 Cloudflare Worker 的 Secret binding 中设置，与 Go 服务同名环境变量保持一致；不要放入 vars、命令参数、仓库或日志。
- SUBSITE_CNAME_TARGET：本次部署统一为 sites.mapleai.dev，与 Go 服务一致；该入口及其子域被保留。仓库 vars 使用同一入口。
- SUBSITE_RESERVED_DOMAINS：逗号分隔的额外保留 hostname，与 Go 的同名配置对齐；本例为 www.mapleai.dev。
- apex、api.mapleai.dev、sites.mapleai.dev、mail.mapleai.dev、www.mapleai.dev 永久保留；多层子域不作为 tenant。配置限定在 mapleai.dev 域内。

Go 服务应已经设置 SUBSITE_ENABLED=true，并使用同一个 SUBSITE_EDGE_SECRET。密钥轮换先让 Go 接受新 current / 旧 previous，再更新 Worker secret，确认后移除 previous；不要在两个入口间反复重放未知提交。

## 最小部署与 DNS

以下为部署步骤，本次交付没有执行 Cloudflare 变更。

1. 主站 mapleai.dev 保持已有 Cloudflare 代理 / Tunnel 入口。所有 HTTP(S) 分站与 CNAME_TARGET 的 DNS 使用橙云代理；不创建指向源站 IP 的 A/AAAA 或 DNS-only 绕行记录。
2. 创建 sites.mapleai.dev 的代理 CNAME，目标为 mapleai.dev；此记录只作公共路由目标。创建一条橙云代理的 *.mapleai.dev CNAME，目标为 sites.mapleai.dev，保留已有入口的精确 DNS 记录。新分站不需要逐个添加 Worker route。
3. 在 Cloudflare 中创建模块 Worker，入口为 worker.mjs，配置上述 vars / secret。已有 Wrangler 的环境也可在此目录使用 wrangler deploy；先保持 routes=[]，无需安装本项目依赖。
4. 保存部署前 zone routes 的原始 list 回执（本次根代理观察为 []）。**先创建精确 no-script route 排除**：mapleai.dev/*、api.mapleai.dev/*、sites.mapleai.dev/*、mail.mapleai.dev/*、www.mapleai.dev/*，以及额外保留 hostname 的相同精确 pattern；这些 route 不设置 script。apex 显式排除，不依赖 wildcard 是否覆盖 apex 的解释。
5. 确认排除项实际存在后，仅添加一条 *.mapleai.dev/* route，script 指向本 Worker。Cloudflare 最具体 route 优先；精确 no-script 排除使原主站/API/保留入口不执行 Worker，继续原有 Cloudflare/Tunnel 链路。固定主站子请求也由 apex no-script 排除避免再次进入本 Worker。
6. 每个实际分站仍须在管理台完成该 hostname 对应的验证与启用。使用不同 tenant 验收登录、注销、OAuth 回站、SSE 与 WebSocket，并确认 apex/API/sites/mail/www 入口效果与部署前一致；错误 tenant / 伪造内部头不得选择另一站。Cloudflare route、TLS 和真实网络协议效果需在实际部署后验收。

## 本地聚焦测试

使用已有 Node，不安装依赖：

    node --test deploy/subsite-edge/worker.test.mjs

mock fetch 只验证固定上游、伪造头覆盖、保留入口、逐字 POST body、SSE/取消、WebSocket response 原对象、redirect 零跟随及连接错误零重放。没有发线上请求；WebSocket 的 101 使用 Node fixture，不等于 Cloudflare 上的真实握手测试。

当前 26 个测试均通过，包含 apex/api/sites/mail/www 与 CNAME_TARGET 误入 Worker 时零 fetch、通用 503 的边界。该 503 不会作用于被 Cloudflare 精确 no-script route 排除的请求，因为这些请求根本不调用 Worker。Node mock 没有模拟或冒充 Cloudflare route 选择验收；真实排除项与 wildcard 的匹配效果由部署后的原始回执和实际入口验证确认。

依据：
- Cloudflare Request / redirect / cache：https://developers.cloudflare.com/workers/runtime-apis/request/
- Cloudflare Routes / 最具体匹配与 no-script 排除：https://developers.cloudflare.com/workers/configuration/routing/routes/
- Cloudflare WebSockets：https://developers.cloudflare.com/workers/runtime-apis/websockets/
- OWASP Authentication / Session Management Cheat Sheets：https://cheatsheetseries.owasp.org/
