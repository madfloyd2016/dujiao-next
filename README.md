# Dujiao-Next

Dujiao-Next is a digital goods e-commerce platform. This repository contains the complete
application: the Go backend, the customer storefront, and the admin panel.

> 本分支是基于 [Dujiao-Next](https://github.com/dujiao-next/dujiao-next/tree/48c968a14c15bba2b2429c5a28a520c163a66e5c) 的独立加固版。
> 部署请先阅读[加固版说明](#部署独立加固版)，尤其是旧库迁移和密钥备份要求。
> 本分支关闭了后台广告外联和在线替换程序文件的功能。更新前请复核本仓库的变更并手动构建。

## Tech Stack

| Layer | Stack |
| --- | --- |
| Backend | Go 1.26 · Gin · GORM · SQLite / PostgreSQL |
| Auth | JWT (separate admin / user realms) · Casbin RBAC · TOTP 2FA |
| Async | asynq on Redis (required for background jobs and one-time login challenges) |
| Config | Viper (`config.yml`) |
| Frontend | Vue 3 · Vite · TypeScript · Tailwind CSS v4 · pnpm 10 |
| Admin UI | shadcn-vue / reka-ui |

## Repository Layout

```
.
├── cmd/server/               # entry point; also hosts the `admin` operator subcommands
├── internal/
│   ├── app/                  # composition root
│   │   ├── container/        # dependency-injection container
│   │   ├── httpserver/       # Gin router, route groups, middleware
│   │   └── jobs/             # asynq worker service and consumers
│   ├── bootstrap/            # per-module wiring (adapters.go + wiring.go)
│   ├── modules/              # 35 business modules — one vertical slice per domain
│   ├── workflows/            # use cases that span several modules
│   ├── platform/             # framework-facing infrastructure
│   │   ├── database/gormdb/  # connection, auto-migration
│   │   └── http/             # response envelope, Gin helpers
│   ├── shared/               # dependency-free primitives (money, jsonmap, serial …)
│   ├── authz/                # Casbin RBAC: policy model, built-in role seeds
│   ├── web/                  # SPA embedding and mounting (build-tag gated)
│   ├── architecture/         # architecture guard tests — no production code
│   ├── cache/ config/ constants/ crypto/ i18n/ logger/ queue/ version/
│   └── admincmd/ htmltext/ persistence/ telegramidentity/ testkit/ upstream/
├── frontend/
│   ├── admin/                # admin panel SPA        (dev :5174)
│   └── user/                 # customer storefront SPA (dev :5173)
├── config.yml.example
├── Dockerfile                # single full-stack image
└── .goreleaser.yaml
```

Runtime directories created on first start: `db/` (SQLite), `uploads/`, `logs/`.

## Architecture

A modular monolith. Each domain under `internal/modules/<name>/` is a vertical slice with its
own layers:

| Layer | Holds | May import |
| --- | --- | --- |
| `domain/` | entities, value objects, business invariants | nothing from the other layers |
| `application/` | use cases, port interfaces | `domain`, `contract` |
| `infrastructure/` | GORM stores, gateways, queue adapters | `domain`, `application` ports |
| `transport/` | HTTP handlers, presenters | `application` contracts |
| `contract/` | port interfaces the application layer depends on, and the module's public surface for other modules | — |

**These rules are enforced by tests, not convention.** `internal/architecture/` parses every
import in the tree and fails the build on violations. The main ones:

- `domain` must not reach into `application`, `infrastructure`, or `transport`
- `application` must not import Gin or asynq — no transport libraries in use cases
- only a module's `infrastructure/gormstore` adapter may import GORM
- `transport` depends on application contracts, never on concrete stores
- `internal/shared` stays free of modules, GORM, Gin, and asynq
- `internal/platform` must not depend on business modules

Run them with the rest of the suite: `go test ./internal/architecture/...`

Modules never import each other's internals — they talk through `contract/`, and the wiring
lives in `internal/bootstrap/<module>/`.

### RBAC

Every `/api/v1/admin/...` route passes through Casbin. The permission catalog is generated
from the live route table, but the **built-in roles are hand-maintained** in
`internal/authz/bootstrap.go`. Adding an admin route without adding it to a role seed leaves
that route reachable only by the super admin. `internal/app/httpserver/rbac_coverage_test.go`
checks that every registered route is covered. The additional super-admin checks in
`internal/authz/service.go` take precedence over stored grants and admin API tokens.
An existing bootstrap username never restores a revoked super-admin grant at startup.

## Build Tags

| Tag | Effect |
| --- | --- |
| *(none)* | API only. No SPAs mounted — the default for local development. |
| `fullstack` | Embeds `internal/web/dist/{admin,user}` into the binary via `go:embed`. |
| `release` | Production behavior for outbound URL building. |

`go:embed all:dist/admin all:dist/user` requires **both** directories to exist, so a
`fullstack` build fails outright if the frontends were not built first. A plain `go build`
does not compile `embed_fullstack.go` — after touching `internal/web/`, verify with
`go build -tags release,fullstack ./cmd/server`.

## Run Modes

```bash
./dujiao-next                 # all    — HTTP server + background worker (default)
./dujiao-next -mode api       # HTTP server only
./dujiao-next -mode worker    # background worker only
```

Operator subcommands ship in the same binary, so a container needs no extra tooling:

```bash
./dujiao-next admin list-admins
./dujiao-next admin reset-password
./dujiao-next admin reset-2fa
```

## Frontend Notes

Two independent SPAs, both built with Vite and embedded at release time.

**Mount points.** The storefront is served at `/`; the admin panel at `web.admin_path`
(default `/admin`). `/api`, `/uploads`, and `/health` are reserved prefixes — an unmatched
path under them returns 404 instead of falling through to the SPA shell. Adding a new
top-level backend prefix means updating `reservedPaths` in `internal/web/handler.go`.

**The admin base path is resolved at runtime, not at build time.** Since `web.admin_path` is
configurable, `pnpm run build:fullstack` only injects a `<base href="__DJ_ADMIN_BASE__/">`
placeholder, which the server rewrites on startup. Consequences for admin code:

- native `<a href>` and `window.location` navigation must go through `adminUrl()` in
  `src/utils/adminBase.ts`
- `<router-link :to>` and `router.push()` must **not** — vue-router already carries the base,
  and prefixing again yields `/admin/admin/...`

**Storefront templates.** The customer frontend ships more than one look, selected by the
`storefront_template` site setting (`classic`, `vault`). Template pages live in
`src/templates/<name>/` and fall back to `src/views/` when a page has no template-specific
version; see `src/templates/registry.ts`. Append `?template=vault` to preview one locally.

**i18n.** Both frontends and all API responses are localized — Simplified Chinese, Traditional
Chinese, and English. Do not hard-code user-facing strings on either side.

## 部署独立加固版

### 构建与首次配置

从本 fork 的 `security/hardened` 分支构建，记录部署的提交号。上游安装脚本和上游镜像不包含这些更改。本仓库的安装脚本依赖本 fork 自行发布的二进制归档，首次部署可直接从源码构建。

```bash
git clone --branch security/hardened --single-branch https://github.com/madfloyd2016/dujiao-next.git
cd dujiao-next
git rev-parse HEAD
docker build -t dujiao-next:local .
(umask 077 && set -C && cat config.yml.example > config.yml)
```

- 在受信终端分别运行三次 `openssl rand -hex 32`，将三个独立的随机值分别填入 `app.secret_key`、`jwt.secret`、`user_jwt.secret`。保护配置文件，密钥与数据库备份分开保管。**已有数据库必须沿用原来的 `app.secret_key`**，直接替换会导致数据无法解密。
- 保持 `server.mode` 为 `release`。本机二进制默认监听 `127.0.0.1`。Docker 容器内将 `server.host` 改成 `0.0.0.0`，只在宿主机回环地址发布端口。为 `web.admin_path` 设置独立路径。
- 在私有网络准备有密码的 Redis，分别配置 `redis` 和 `queue` 的主机、端口、密码和不同库号。Docker 中用 Redis 的内部 DNS 名称。不要向公网发布 Redis 或数据库端口。二次验证登录需要可用的 Redis，异步发货和超时任务需要队列与 worker。
- 用 HTTPS 反向代理，覆盖客户端自行传入的转发头。`server.trusted_proxies` 仅填服务实际看到的代理地址，验证客户端 IP 能正确区分。保持同源，跨域时在 `cors.allowed_origins` 逐条列出可信 HTTPS 来源。限制后台页面和整个 `/api/v1/admin` 入口仅供 VPN 或指定地址访问。
- 下例假设 Redis 已接入名为 `shop-private` 的 Docker 网络。Linux 宿主机上确保容器用户 `10001:10001` 可读挂载的配置文件，例如由 root 持有、组设为 10001、权限设为 0640。使用绑定目录时还须允许该用户写入数据、上传和日志目录。

```bash
docker run -d --name dujiao-next --network shop-private \
  -p 127.0.0.1:8080:8080 --cap-drop=ALL --security-opt=no-new-privileges \
  --mount "type=bind,src=$PWD/config.yml,dst=/app/config.yml,readonly" \
  -v dujiao-db:/app/db -v dujiao-uploads:/app/uploads -v dujiao-logs:/app/logs \
  dujiao-next:local
curl --fail http://127.0.0.1:8080/health
```

### 旧库迁移与回滚

新库自动初始化。检测到已有卡密、支付渠道、发货或采购记录时，首次启动会要求显式迁移。迁移会修改数据格式，先用副本演练。

1. 关闭流量，停止所有旧版 API 和 worker，确认没有其他写入。完整备份数据库、上传文件、配置和原程序，验证能恢复，预留事务日志和磁盘空间。
2. 只启动一个加固版进程，临时设置 `DJ_MIGRATE_PLAINTEXT=1`。Docker 运行时将 `-e DJ_MIGRATE_PLAINTEXT=1` 放在镜像名前，并挂载**原数据库**及匹配的配置。字段转换与密钥校验记录在同一个事务里提交。
3. 成功后移除迁移变量，用同一密钥重新启动，核对卡密、支付配置和历史交付记录，再恢复 worker 与流量。迁移期间禁止新旧版本混用。回滚时恢复迁移前的备份、配置与对应版本，切勿让旧程序直接写入新库。

加密范围包括卡密正文、支付渠道配置、发货正文和采购单的上游交付正文。卡密搜索改为忽略大小写的完整匹配。订单个人信息、结构化物流、导出、邮件和迁移前的数据库快照仍需单独保护。历史备份和数据库日志中可能留有迁移前的内容。

### 开放收款前

- 首次启动后立即更换初始管理员密码，清空 `bootstrap` 中的临时凭据，保护启动日志，启用管理员二次验证并离线保存恢复码。确认至少保留一名可登录的超级管理员。复查普通账号与 API Token 的权限，尤其是授权、卡密导出和重置二次验证。
- 新配置的管理员令牌默认有效 4 小时。新游客订单密码至少 12 个字符，已下单的游客仍可使用原密码。新装默认开启下单风控，每个游客 IP 最多同时有 2 笔待支付订单，同一商品每单最多 1 件，会员同一商品每单最多 10 件。已有设置优先，升级后手动核对。
- 在支付商沙箱验证签名、重复通知、失败重试、余额退款和库存释放。逐笔核对收款与发货记录，确认异常订单能告警和人工处理。不要仅凭健康检查判断可以正式收款。

## Quick Start (Develop)

Run the backend and the two frontends separately for hot reload:

```bash
go mod tidy && go run ./cmd/server   # :8080 — API only, no SPAs mounted

cd frontend/user  && pnpm install && pnpm run dev   # :5173
cd frontend/admin && pnpm install && pnpm run dev   # :5174
```

Both dev servers proxy `/api`, `/uploads`, `/sitemap.xml`, and `/robots.txt` to
`localhost:8080`. In production everything is same-origin, so these proxies are a
development-only concern.

> Use `pnpm` via corepack. `pnpm --dir X` does not read the `packageManager` field of the
> target directory and will pick the wrong version — `cd` into the package first.

## Building the Full-Stack Binary

```bash
goreleaser build --snapshot --single-target --clean
```

This builds both frontends, embeds them, and compiles with `-tags fullstack` — the same path
CI uses for releases. The manual equivalent:

```bash
(cd frontend/admin && pnpm run build:fullstack)   # injects the <base> placeholder
(cd frontend/user  && pnpm run build)
rm -rf internal/web/dist && mkdir -p internal/web/dist
cp -r frontend/admin/dist internal/web/dist/admin
cp -r frontend/user/dist  internal/web/dist/user
go build -tags release,fullstack -o dujiao-next ./cmd/server
```

Note that admin uses `build:fullstack`, not `build`. Plain `build` produces a bundle pinned to
`/`, which silently breaks a custom `web.admin_path`.

## Testing

```bash
go test ./...                              # full suite
go test ./internal/architecture/...        # dependency and layering guards
go test ./internal/modules/order/...       # one module

cd frontend/user  && pnpm run build        # includes vue-tsc type checking
cd frontend/admin && pnpm run build
```

Health check endpoint: `GET /health`

## Notes on Data Access

SQLite runs with `MaxOpenConns=1`. A store opens a transaction through
`WithinTransaction(func(tx contract.Transaction) error)`, and every query inside the closure
must go through that `tx` handle or a store bound to it via `WithTx(tx)`. Reaching for the
global DB handle instead asks for a second connection that will never be granted, deadlocking
the process — including indirectly, by calling a service that queries on its own. Read any
settings you need *before* opening the transaction, and keep outbound HTTP calls (payment
gateways and the like) outside it.

## Upstream reference

- [Dujiao-Next documentation](https://dujiao-next.com) covers upstream functionality. Follow the deployment instructions in this branch for this build.
