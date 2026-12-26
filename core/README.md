# Ressu Core

Ressu 阅读器的后端核心。

该 module 独立是为了与 GUI 解耦，可被 Web 服务、CLI 或其他前端复用；桌面壳的原生界面在
`mygoui` module，`core` 不得依赖它或 `mygo`。

`core` 只对外暴露 `app` 一个包：前端只允许 import `github.com/sdttttt/ressu/core/app`，
门面重导出的内部类型和构造器足够完成启动装配与交互；其余包全部在 `internal/` 下，禁止
外部导入。

## 包一览

除 `app` 外所有包都在 `internal/` 下，路径相应为 `core/internal/<包名>`：

| 包            | 作用                                                           |
| ------------- | -------------------------------------------------------------- |
| `rss`         | 订阅源抓取与解析：RSS 0.9x/1.0/2.0、Atom、JSON Feed、OPML 读写  |
| `sanitize`    | 基于 bluemonday 的正文 HTML 清洗与链接绝对化                   |
| `icon`        | 订阅源图标发现、下载校验、体积限制                              |
| `store`       | bbolt 单文件持久化：订阅、文章、偏好、图标缓存、迁移            |
| `media`       | 正文图片安全下载、磁盘缓存；缓存本身是一个 `http.Handler`       |
| `service`     | 业务入口：订阅增删刷新、文章列表/搜索/分页、偏好、快照拼接      |
| `app`         | 应用门面（入站端口）：界面能力的唯一入口、`UI` 接口与 DTO       |
| `event`       | 统一事件 DTO 与串行发布器 Hub（sink 注入，发布者不带传输层）    |
| `task`        | 后台任务队列：单消费者、交互插队、同 key 合并、按 key 取消      |
| `status`      | 服务状态的内存镜像模型（供状态栏等只读消费）                    |
| `logging`     | 可选的日志文件封装；`Debug` 仅在 `debug` build tag 下输出        |
| `buildinfo`   | 从 Go 构建元数据读取构建日期，缺少 VCS 信息时回退可执行文件修改时间 |
| `textmetrics` | 正文字数统计                                                    |
| `limitreader` | 带体积上限的 `io.Reader`                                        |

`internal/service` 不 import `mygo` 或任何 GUI 包；`internal/event` 的 sink 注入设计保证
发布器不依赖传输层。`app` 持有 `UI` 接口（出站端口），只使用视图无关的 DTO，由
`mygoui.NativeUI` 实现；`app` 通过 `export.go` 重导出内部包的类型与构造器（如
`OpenStore`、`NewHub`、`NewFeedsWithHub`、`Prefs`、`Model`），外部代码不需要也不允许
直接引用内部包。

## 订阅源抓取与解析

- `rss.ValidateURL` 只接受带 host 的绝对 `http`/`https` URL；`file:`、`javascript:` 和相对
  地址都返回 `ErrInvalidURL`。
- `rss.Fetch` 发送 `User-Agent: Ressu/0.1 (+https://github.com/sdttttt/ressu)`、偏向订阅源的
  `Accept`，以及可用的 `If-None-Match`/`If-Modified-Since`。请求和读取 body 共享 15 秒超时；
  响应最多读取 16 MiB；非 200/304 状态直接报错。
- `rss.Parse` 使用 gofeed 读取 RSS 0.9x/1.0/2.0、Atom 和 JSON Feed。GUID 缺失时先退回
  链接，再由标题和内容哈希合成：条目有日期时把日期一并拼入，没有日期则不带任何时间，
  否则每次刷新都会被当成新文章；标题也缺失时使用 GUID。频道和文章里的相对链接按订阅源
  地址解析为绝对地址，摘要去掉 HTML、折叠空白并截断。
- 正文在 `core/internal/sanitize` 基于 bluemonday 清洗后入库；链接和媒体地址按文章地址补全。
  损坏 XML 或不是订阅源的页面返回错误，由服务层展示给用户。
- 订阅源图标由 `core/internal/icon` 在 Go 端解析：优先 feed 内置图标，其次站点 favicon 链接，最后
  `/favicon.ico`。只允许位图、http/https、256KB 以内，并通过 bbolt 缓存。

## 刷新流程与事件

- `Feeds.Add` 先校验 URL、检查重复，再立即抓取一次并保存频道元数据与首批文章；成功后
  广播 `feeds.changed` 和 `posts.changed`。`Feeds.Update` 修改订阅源地址或名称：地址变更会
  立即重抓并合并文章（重置 ETag/Last-Modified），查重排除自身；非空名称写入
  `Feed.CustomTitle`，`refreshOne` 刷新元数据时跳过自定义标题，清空名称则下次刷新回落到
  频道标题。`Feeds.Test` 校验并预览地址，查重同样支持排除自身（编辑时复测原地址）。
- `Feeds.RefreshAll` 用手动全量刷新，`maxConcurrent = 2` 信号量并发，每个订阅完成广播
  `sync.progress`，批次开始/结束广播 `sync.started`/`sync.finished`。
- `Feeds.RefreshStale` 供启动和回前台自动刷新：只抓 `LastFetchedAt` 为空或早于 5 分钟的
  订阅源，复用全量刷新的单飞与并发逻辑；已有刷新时返回 `ErrRefreshing`。
- `refreshOne` 把 ETag 与 Last-Modified 交给 `rss.Fetch`；304 映射为 `rss.ErrNotModified`
  （保留文章，只清除错误并更新 `lastFetchedAt`）。失败把错误写入 `Feed.LastError` 并广播
  `feeds.changed`，订阅和已存文章保留。
- 成功抓取后调用 `store.MergePosts`，再刷新频道元数据与校验器；合并后重新读取 Feed，
  因为未读数已在事务中重算。合并到的文章经 `Feeds.autoTagFeed` 交给打标回填任务
  （队列化服务提交、无队列内联匹配）。
- OPML：`core/internal/rss/opml.go` 负责解析（跳过无 `xmlUrl` 的目录）和导出；
  `core/internal/service/opml.go` 汇总导入结果（`ImportSummary`），导入复用 `Feeds.Add`。
- `Posts.List` 在服务端完成未读/星标筛选、搜索和分页，返回 `{posts,total,unread}`；
  默认每页 100、上限 500。未读数由文章推导：`Feed.Unread` 是启动时从文章全量推导、
  运行期在内存维护的缓存，磁盘值不作为真相来源（任何漂移重启即自愈）；合并时重算，
  单条已读变化时增减，全部已读时清零；`Store.UpdateFeed` 只改元数据，忽略调用方传入
  的未读数。
- `Posts.Get` 按偏好 `MarkReadOnOpen` 自动标已读（失败不阻塞阅读）并广播
  `post.updated`；`Posts.ToggleRead` 翻转已读并返回最新摘要。
- `Posts.ExtractFullText` 按需抓原文页提取正文（`core/internal/extract`，readability），
  复用 sanitize 清洗管线，Go 代理模式的文章图片同样重写；结果只经 `post.fulltext` 事件
  推给阅读层，不落库，重新打开文章时回落到订阅源提供的正文。队列化的服务把提取作为
  交互任务（`SubmitInteractive`）执行，插队到后台任务之前：提取互斥，同一时间只跑一篇，
  提交另一篇文章或 `Posts.CancelExtractExcept` 命中时取消在跑的那篇（`app.SelectPost`
  在切换文章时调用），等待方经任务的 `Done` 信号得知任务离队；无队列构造器保持内联。
- 事件由 `internal/event.Hub` 串行发布：先分配递增 `revision`、更新时间，再更新 `status.Model`
  镜像，最后交给 sink。任何改变订阅或未读状态的服务方法都应广播。
- 后台任务经 `internal/task.Queue` 串行执行：单消费者 goroutine，`SubmitInteractive` 插队到
  背景任务之前，同 key 的任务在 running 或 pending 时合并（重复提交被丢弃），`Cancel` 按
  key 取消 running（经其 context）或直接移除 pending；任务 panic 不影响后续任务。任务生命
  周期广播 `task.started`/`task.progress`/`task.finished`（载荷 `TaskState`，finished 的
  非空 `Err` 是失败或取消文案），关闭队列时 pending 任务丢弃且不发事件。任务可带 `Done`
  通道，任务因任何原因离队时关闭（完成、取消、关闭丢弃），供队列外等待方阻塞。
- 现有两个任务：刷新（`sync`/`sync:feed:<id>`，进度对齐 `sync.*` 事件）与打标回填
  （`tag-backfill`，无 Total，全量幂等）。回填的三个入口——启动、`Tags.Create` 之后、
  刷新合并文章之后（`Feeds.autoTagFeed`）——提交同一 key，合并语义把一波触发压成一次
  扫描；回填进行中新建的标签若错过该次扫描，由下一次触发或启动回填兜底。

## 持久化

数据库是单文件 bbolt（`ressu.db`，文件模式 0600）：

| 桶         | 键                | 值                                                      |
| ---------- | ----------------- | ------------------------------------------------------- |
| `feeds`    | 8 字节大端订阅 id | 整个 `Feed` 的 JSON：元数据、ETag/Last-Modified、未读数缓存 |
| `posts`    | 订阅 id（嵌套桶） | 每个 GUID 一条 `Post` 的 JSON                           |
| `settings` | `prefs`           | 整个 `Prefs` 的 JSON                                    |
| `icons`    | 订阅 id（嵌套桶） | `data` 键存原始图片字节；`meta` 键存缓存元数据 JSON     |
| `tombstones` | 订阅 id（嵌套桶） | 被保留上限裁掉的文章：GUID 一条，值是 1 字节状态位（已读、星标） |

- `Store` 在内存缓存订阅和偏好，文章每次从数据库读取；一把互斥锁串行化写操作；返回的
  slice 会克隆。bbolt 的文件锁意味着同一数据目录只能有一个进程打开数据库。
- `settings/schemaVersion` 记录数据库版本；修改持久化结构必须兼容旧记录，或在
  `internal/store/migrate.go` 加入迁移。
- `MergePosts` 按 GUID 合并：已有文章保留 `read`、`starred`、`fetchedAt` 和 `publishedAt`
  （订阅源改了日期或不给日期，都不会把文章顶到列表最前），其余字段刷新；按 `publishedAt`
  倒序，裁剪到该源的保留上限（`Feed.KeepCount` 大于 0 时用它，否则用 `Prefs.PostsPerFeed`；
  星标文章不受上限约束），并重算未读；它在一个事务里重写该订阅的整个文章桶。被裁掉的
  文章连同状态记入墓碑：之后再出现在订阅源里不计入新增，上限调大后带着原状态回来；
  墓碑只覆盖最近一次合并见过的文章，退订时一并删除。`UpdatePost` 和 `MarkAllRead` 只写
  受影响的数据。
- `AddFeed` 使用“当前最大 id + 1”；删除最高 id 后该 id 会被复用。
- 远程资源访问方式全局默认存于 `Prefs.RemoteResources`；每个订阅源可用
  `Feed.RemoteResources` 覆盖（空串 = 跟随全局，新增时由界面写入当时的全局值），
  `Posts.Get` 按文章所属订阅源的判断决定是否经 `media.RewriteHTML` 走本地缓存。
  每源文章保留数同理：`Feed.KeepCount` 为 0 跟随 `Prefs.PostsPerFeed`，正数覆盖并
  限幅到 50–2000（`MinPostsPerFeed`/`MaxPostsPerFeed`），由 `Feeds.Add`/`Update`
  归一化。
- `Prefs.Normalize` 替换越界值：未知主题回落 `system`，未知字号回落 `medium`，
  `postSort` 不是 `fetched` 就回落 `published`，`openLinks` 不是 `window` 就变成
  `browser`，`remoteResources` 不是 `webview` 就回落 `goProxy`，`postsPerFeed` 限制在
  50–2000（默认 500），`imageCacheLimit` 限制在 32–512 MB（默认 256），面板宽度恢复
  `[18,30]`；字体族偏好（`UIFontFamily`/`ArticleFontFamily`）默认 `system` 关键字，
  只放行预设或净化后的自定义 CSS font-family 列表（旧库的空值自动迁移为
  `system`），`articleFontSize` 为 0 表示跟随界面缩放、自定义限 12–28 px，
  `articleLineHeight` 默认 1.78、限 1.2–2.4，越界回落默认值。偏好默认值只以
  `store.DefaultPrefs` 为准。
- `Post.Content` 是入库前清洗后的 HTML，`Post.Summary` 是截到 280 个字符的纯文本。

## 示例代码

```go
package main

import (
	"context"
	"log"

	"github.com/sdttttt/ressu/core/app"
)

func main() {
	// 1. 打开（或创建）数据库：用户数据目录下的 ressu.db。
	st, err := app.OpenStore("./data")
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	// 2. 创建事件 Hub。sink 是事件出口：推给 SSE、WebSocket、
	//    终端日志或任何你的前端；传 nil 则只更新内存镜像。
	model := app.NewStatusModel("0.1.0")
	hub := app.NewHub(model, func(e app.Event) error {
		log.Printf("event %s rev=%d", e.EID, e.Revision)
		return nil
	})

	// 3. 组合业务服务。
	feeds := app.NewFeedsWithHub(st, hub)
	posts := app.NewPostsWithMediaAndHub(st, nil, hub)
	settings := app.NewSettings(st)

	// 4. 正常使用：订阅、刷新、读文章。
	ctx := context.Background()
	feed, err := feeds.Add(ctx, "", "https://example.com/feed.xml", "", 0)
	if err != nil {
		log.Fatal(err)
	}
	summary, err := feeds.RefreshAll(ctx)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("updated=%d new=%d failed=%d", summary.Updated, summary.New, summary.Failed)

	page, err := posts.List(app.PostQuery{FeedID: feed.ID})
	if err != nil {
		log.Fatal(err)
	}
	for _, post := range page.Posts {
		log.Println(post.Title)
	}
	_ = settings
}
```
