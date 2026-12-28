# AGENTS.md

Ressu 是一个免费的桌面 RSS 阅读器：Go 进程抓取、解析、持久化订阅数据，经 MyGO 绑定交给
内嵌的 SolidJS 阅读页；订阅源栏、文章列表、文章头部和状态栏由 MyGO 原生 UI 渲染，页面只
负责阅读区正文。面向用户的介绍在 `README.md`。

本文件是仓库级开发说明（精简版）：只保留跨模块约定，**各子系统的细节已拆到包级 README，
动手前先读对应文档**：

| 主题                                 | 文档                       |
| ------------------------------------ | -------------------------- |
| 后端核心：抓取、持久化、刷新、事件   | `core/README.md`           |
| 应用门面与绑定分工                 | `core/app/README.md` |
| 原生界面：布局、侧栏、列表、窗口、快照 | `mygoui/README.md`  |
| 阅读页前端结构与安全约定             | `webview/README.md` |

## 快速约束

- 工具链：MyGO CLI 由 bun 依赖 `mygo-cli` 固定（`bun run dev`/`build`/`generate`），Go 与
  Bun 版本由 `mise.toml` 固定（mise 用户自动获得对应工具链）。前端依赖只用 Bun 管理
  （根 `package.json` + `bun.lock`），不要引入 npm/pnpm/yarn 配置。
- Go 代码、标识符、代码注释、文档注释和提交信息用英文；界面字符串、toast、README 和
  `AGENTS.md` 用简体中文。
- 提交遵循 Conventional Commits，例如 `feat: ...`、`fix(ui): ...`、`docs: ...`。破坏性
  改动加 `!`。
- WebView 前端不得直接访问网络（`fetch`、`XMLHttpRequest`、`WebSocket`、`EventSource`）。
  新数据入口必须走 Go 绑定。唯一例外是开发期 vite dev server 自身的 HMR 通道，产物
  代码不得包含任何网络调用。
- 不要手改生成物：`build/`、`.mygo/`、`webview/dist/`、`webview/src/mygo.ts`。唯一例外
  是 `mygoui/about/licenses.json`（开源许可数据）：它是 go:embed 输入，必须提交入库；
  依赖变更后用 `bun run generate:licenses` 重新生成，CI 会校验其未过期。
- 只改与任务相关的代码。不要顺手修复无关失败，也不要在任务中新增 ESLint/Prettier 配置。
- `gofmt` 必须干净（仓库带 `.golangci.yml`，启用 standard lint 集，外加 gosec、revive、
  unconvert、unparam、misspell、intrange、copyloopvar、usestdlibvars、wastedassign；
  gofmt/goimports formatter；`_test.go` 豁免 errcheck/gosec/unparam）。提交前在根目录、
  `core/`、`mygoui/` 各跑一次 `golangci-lint run ./...`。

## 技术栈与模块

| 层     | 选择                                                              |
| ------ | ----------------------------------------------------------------- |
| 外壳   | MyGO 1.0.0-beta.17（`github.com/egoist/mygo`），Go，无 cgo，系统 WebView  |
| 后端   | Go 1.27.5，`mmcdole/gofeed` 1.7，bbolt 1.5                        |
| 前端   | Vite + SolidJS + TypeScript（最小依赖，Bun 管理），内嵌系统 WebView |
| 存储   | 用户数据目录下的 bbolt 单文件数据库 `ressu.db`                     |
| 平台   | 以 Windows 为主，同时支持 Linux 与 macOS                          |
| 许可证 | 0BSD                                                              |

清单是三个 Go module：根 `go.mod`（桌面壳）、`core/go.mod`（阅读器后端）和
`mygoui/go.mod`（MyGO 原生界面），由根目录 `go.work` 串成 workspace；各 go.mod 里的
`replace` 仅作脱离 workspace 单独构建的兜底。`core` 不得依赖 `mygo` 或 `mygoui`，保证
可以单独被 Web 服务、CLI 或移动端前端复用；`core` 只通过 `core/app` 对外暴露能力，
其余包全部在 `core/internal/` 下，禁止外部导入。

## 目录结构

```text
main.go                   极简启动器，只调用 mygoui.Run()
go.work                  串联根、core、mygoui 三个 module 的 workspace
core/                    独立后端 module，细节见 core/README.md
  app/                   唯一对外暴露的应用门面（入站端口）+ UI 接口、DTO 与
                         内部包重导出，细节见 core/app/README.md
  internal/              后端实现（rss/icon/sanitize/store/media/service/event/
                         task/status/logging/buildinfo/textmetrics/limitreader/
                         safedial/extract），禁止 core 树以外的代码导入
mygoui/                  原生界面 module（启动装配、组合根与各功能包），细节见 mygoui/README.md
  run.go / menu_*.go     启动装配与 macOS 菜单
  webendpoint/           MyGO 绑定适配（Feeds/Posts/Settings/Snapshot/Status）
webview/                 阅读页与快照页前端（Vite + SolidJS + TS），细节见 webview/README.md
  index.html / snapshot.html  两个 vite 入口
  src/reader/ src/snapshot/   页面源码；src/mygo.ts 是生成的类型化绑定
  dist/                       vite 产物（生成物，frontendDist 指向这里）
package.json / bun.lock  前端依赖清单（Bun 管理，vite/tsc 脚本）
resources/               打包图标
mygo.config.ts           MyGO CLI 配置（defineConfig 类型化；版本号取自 package.json，
                         含 frontendDist、devUrl、devCommand/buildCommand、输出目录）
.github/workflows/       CI、打包与发布
```

`build/`、`.mygo/`、`webview/dist/` 和 `coverage/` 都是生成物或本地依赖，已被 git 忽略。

## 构建与测试

首次准备：`go mod download`、`bun install` 和 `bunx mygo doctor`。

| 命令                 | 作用                                                     |
| -------------------- | -------------------------------------------------------- |
| `bun run dev`   | 构建并运行开发版；按 `devCommand` 自动起 vite dev server（HMR），终端里 `r` 重建、`c` 清屏、`q` 退出 |
| `go test ./...`      | 壳 module 单测（`core/`、`mygoui/` 内同样命令跑各自 module） |
| `go vet ./...`       | Go 静态检查（三个 module 分别运行）                      |
| `bun run typecheck`  | 前端 TS 类型检查（`tsc --noEmit`）                        |
| `bun run build:web`  | 只构建前端到 `webview/dist`（调试用）                     |
| `bun run generate:licenses` | 重新生成开源许可数据 `mygoui/about/licenses.json`（生成物，需提交） |
| `bun run build` | 按 `buildCommand` 构建前端、内嵌并打包到 `build/`         |
| `bunx mygo vet`   | MyGO 的 Go vet 与原生 UI 生命周期检查（CI test job 的 Linux 上运行） |

注意：

- 运行中的 `mygo dev` 可能与 `mygo generate` 冲突并导致生成超时；重新生成前先退出开发版。
- 发布必须显式传 `-platform`；CI 分别构建 `windows/amd64`、`linux/amd64`、
  `darwin/universal`。Windows 10 需要 WebView2 Runtime；Linux 需要 WebKitGTK 4.1 与
  AppIndicator 相关包。
- Go 集成测试绑定本地 httptest 端口，受限沙箱需允许本地监听。

## 架构总纲

数据自上而下走 `webview -> mygoui/webendpoint -> core/app -> service`，副作用自下而上由
`core/app` 回调给原生层；`core/internal/service` 只有业务逻辑，`core/app` 的 `App` 是界面能力的
唯一入口，`mygoui/webendpoint` 只做绑定适配。三者的完整契约见
`core/app/README.md`，事件 EID 清单与语义见 `core/README.md`，原生侧消费见
`mygoui/README.md`，页面侧消费见 `webview/README.md`。

几条跨层铁律：

- 每类事件一个类型化通道：`mygoui/webendpoint/events.go` 声明各 `mygo.NewEvent[T]`，
  Hub 串行发布（revision → 更新 `status.Model` 镜像 → sink 按类型 fan-out 到对应通道）。
  不要绕过 Hub；`core` 不 import mygo，事件通道只在 `mygoui/webendpoint` 声明。
- 事件分两类：`sync.*`、`feeds.changed`、`posts.changed`、`selection.changed`、
  `post.selected`、`post.updated` 是领域事件，任何前端都要消费；`appearance.changed`、
  `prefs.changed` 是视图事件，由桌面壳发布，移植其他前端可忽略。
- macOS 菜单项（设置、添加订阅、全部刷新）直接调用 `core/app` 的 `App` 方法，不经页面
  转发；Windows/Linux 没有原生菜单栏。
- 主窗口 1200x800、最小 900x600、`StateKey: "main"`，先 `Hidden` 创建，页面就绪
  （`Status.PageReady`）后显示，5 秒未就绪兜底显示；主窗最小化 5 秒后阅读页 WebView
  销毁省内存，恢复时重建（见 `mygoui/page_lifecycle.go`）。启动仅在 `RefreshOnStart` 为真时
  自动刷新，回前台经 `ForegroundRefresher` 触发 `RefreshStale`（5 分钟节流）。
- 快照入口在原生文章头部，经 `core/app` 的 `RequestSnapshot(parent)` 直接打开采集窗口。

## 代码约定

### Go

- 包注释写在主文件；每个导出标识符都要有以自身名字开头的文档注释。
- 哨兵错误是包级 `errors.New` 值（`store.ErrNotFound`、`store.ErrDuplicate`、
  `rss.ErrNotModified`、`rss.ErrInvalidURL`、`service.ErrRefreshing`）；需要上下文用
  `%w` 包装，错误文本要短且可直接展示在中文通知里。
- 每个持久化或跨绑定字段都要有 camelCase `json` tag。
- 跟随标准库风格：`slices`、`min`/`max`、泛型、`for i := range n`。
- 平台差异用 `//go:build` 拆文件，不要在代码里判断 `runtime.GOOS`。
- `Store` 方法保持加锁；返回切片时克隆。
- 测试与被测代码同目录，不用 mock 库，优先 `t.TempDir()`、`httptest` 和真实数据库。

### WebView 前端

- Vite + SolidJS + TypeScript，依赖保持最小：新增运行时依赖需要在 PR 里说明理由；
  不引入 UI 组件库或 CSS 框架，样式用手写 CSS 语义变量。
- 文件和目录用 kebab-case；页面字符串用简体中文；TS 标识符和注释用英文。
- 绑定调用一律走生成的 `webview/src/mygo.ts`（`mygo generate` 产物），不要直接用
  `globalThis.mygo` 或字符串方法名。
- `Post.Content` 已清洗，可直接进正文容器；其他不可信文本走 Solid 的 `{}` 插值（自动
  转义）或 `textContent`。新增交互先确认原生 UI 是否已承载该能力，只有阅读区能力才
  加入页面。

## 常见改动路径

- 新增后端调用：`core/internal/service` 写业务逻辑（不碰 MyGO）→ `core/app` 加 `App` 方
  法（必要时封装 `mygoui` 方法并实现 `app.UI`，内部类型经 `export.go` 重导出）→
  `mygoui/webendpoint` 对应绑定对象加只做参数/调用方窗口适配的导出方法 → 页面或原生
  组件调用。细节见 `core/app/README.md`。
- 新增事件：`core/internal/event/event.go` 加 EID 和字段，补 `Validate` 与 Hub 发布方
  法，`bun run generate` 更新绑定，在 `webview/src/reader/store.ts` dispatcher 加分支。
- 新增偏好：`store.Prefs`、`DefaultPrefs`、`Prefs.Normalize`（在
  `core/internal/store`）→ `mygoui/settings` 加原生控件 → `mygo generate` 更新绑定 →
  若影响阅读更新 `webview/src/reader/store.ts`。
- 新增快捷键：先确认属于原生列表、主窗口还是正文页，分别接在
  `mygoui/postlist`、`mygoui/app_view.go`、`webview/src/reader/app.tsx`。WebView 焦点下转交
  原生行为的按键必须调用 `Status` 绑定并 `preventDefault()`。
- 新增主题：同步 Go 常量/校验、原生主题、CSS 变量、`webview/src/reader/store.ts`、原生
  设置窗口和测试。

## 测试

- Go：`go test ./...`（三个 module 分别在根目录、`core/`、`mygoui/` 跑）。`rss` 表驱动、
  夹具在 `core/internal/rss/testdata/`；`store` 覆盖创建/合并/裁剪/迁移/图标缓存；
  `service` 用 httptest 跑添加、刷新、304、节流、筛选、分页、搜索、OPML、已读；
  `event` 覆盖校验、revision 顺序、并发与快照；`core/app` 覆盖门面方法与 UI 副作用；
  `mygoui` 子包用 `ui.NewTester` 渲染各原生组件并断言行为（侧栏含选中胶囊滑动测试）。
- 前端：`bun run typecheck`（TS 7 原生编译器，覆盖 `webview/src` 与 vite 配置）；
  `bun run test` 跑 vitest（纯函数用例：`links`/`enclosures`/`offsets`）；`bun run check`
  两者一起。
- E2E 冒烟是实验性的（`scripts/e2e-smoke.py`，构建见 `e2e_automation.go`，种子见
  `e2e/seed`）：起带 automation 插件的构建，经其 socket 协议断言聚合视图与文章渲染；
  仅 `workflow_dispatch` 手动触发（`.github/workflows/e2e.yml`），不进常规验证链。提交前至少运行与改动相关的测试；跨层改动跑
  三个 module 的 `go test`/`go vet`、`bun run check` 和 `bun run build`。

## CI 与发布

`.github/workflows/ci.yml`：`test`（Ubuntu + Windows，setup-bun + `bun install`，跑
Go 测试、`bun run check`、验证构建）→
`release-version`（校验 tag 为 `vYY.M.N` 且与 `package.json` 版本一致）→ `package`（单个
ubuntu runner 上依次 `mygo build -platform` 三平台：mygo 无 cgo，全平台交叉编译；Windows
installer 由 apt 的 NSIS 制作，macOS bundle 经 `macos.signCommand`（`scripts/sign-macos.sh`）
用 rcodesign 做 ad-hoc 签名并以 `ressu-macos.zip` 发布）→
`release`（汇总产物、生成
SHA256SUMS、发 GitHub Release；tag 含 `-` 标记预发布）。另有
`.github/workflows/e2e.yml`：`workflow_dispatch` 手动触发的 automation 插件冒烟
（实验性）。发版时修改 `package.json` 版本号并
打对应 tag。没有自动更新；签名密钥走环境变量，不进仓库。

## 安全

- 订阅源内容不可信：正文必须经 `core/internal/sanitize` 清洗后入库（禁用 script/iframe/form 等，
  链接加 `rel="noopener noreferrer"`）；前端 `innerHTML` 只接收已清洗正文。
- 外链必须经页面 `externalHref()` 与 `action.OpenLink` 双重校验，只允许绝对
  `http`/`https`。
- 快照只写入用户通过原生对话框选中的路径；数据是本地未加密数据库（设置窗口可打开数据
  目录）；没有账号、同步、遥测。
- 页面无 CSP，XSS 防护依赖清洗与 URL 校验；评审必须确认前端没有网络 API 调用。
- 不要提交凭据、用户数据或生成物。
