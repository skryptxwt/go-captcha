# 滑块组件接入指南

适用范围为已有 Portal 登录、注册和找回密码服务，采用 Go 进程内调用和浏览器端 AntiBotClient。本文适用于 [skryptxwt/go-captcha](https://github.com/skryptxwt/go-captcha) 启用独立模块路径后的版本。

## 1. 引入依赖

在各业务模块中把所有 Go import 的前缀从 `github.com/feerichnii/go-captcha/v2` 改成 `github.com/skryptxwt/go-captcha/v2`，同步更新测试和示例。移除旧模块对应的 `replace` 和直接 `require`。若使用 `go.work`，同步检查工作区的替换规则。

将 `REV` 设为包含路径改名的提交哈希或基于该提交发布的版本号。合并前请直接指定提交哈希。内网使用 Go 模块代理时，先确认代理已同步该版本及其依赖。

```sh
go get "github.com/skryptxwt/go-captcha/v2@${REV}"
go mod tidy
go list -m github.com/skryptxwt/go-captcha/v2
go test ./...
```

提交 Go 自动生成的 `go.mod` 和 `go.sum` 变更。直接引用此版本无需 `replace`。保留仓库根目录 LICENSE 及修改记录。

组件支持 github.com/go-redis/redis/v8 v8.11.5，v9 依赖保留以兼容旧调用。两个版本共用 Lua 脚本，只使用传入的连接池。多副本部署共享 Redis 6.2+、持久密钥、策略和同一用途的 KeyPrefix。组件不关闭外部客户端。

## 2. 启动时初始化

从配置中心和素材 RPC 加载必要参数。以下方法放入共享业务包，三个入口复用。score 取值在 (0,1]，按本项目真实鼠标、触屏样本校准。secret 由安全随机源生成并由密钥系统托管，至少 32 字节，不应在每次重启时重新生成。

```go
import (
    redis "github.com/go-redis/redis/v8"
    "github.com/skryptxwt/go-captcha/v2/antibot"
    "github.com/skryptxwt/go-captcha/v2/slide"
)

func NewSlider(client redis.UniversalClient, secret []byte, purpose string,
    backgrounds []string, score float64) (*antibot.SlideService, error) {
    images, err := slide.DecodeBackgrounds(backgrounds)
    if err != nil { return nil, err }
    return antibot.NewSlideService(antibot.NewRedisStoreV8(client), antibot.Config{
        SecretKey: secret,
        KeyPrefix: "portal:captcha:v2:" + purpose + ":",
        FreezeThreshold: 5,
        ForceStrict: true,
        HardRejectScore: score,
    }, images, slide.WithGenGraphNumber(2), slide.WithMinSlotSeparation(70))
}
```

- purpose 由服务端选择固定的 login、register 或 reset。分开前缀意味着三个用途的挑战、限流和冻结独立。跨用途的账号与发送配额仍在 Portal 统一管理。
- 传入现有 Sentinel 或单节点客户端。启动时由业务检查连接可用性。配置、素材、Redis 出错不得退回无校验流程。单进程测试可显式传入 antibot.NewMemoryStore()。
- 支持 JPEG、PNG 的原始 Base64 及 data URL。已有 image.Image 列表可直接传给构造函数，初始化后保持图片只读。小图等比裁切放大，大图沿用纹理选区。内置拼图默认生效。要自定义形状，可继续使用 slide.NewBuilder 及 WithGraphImages。默认画布 300×220，响应的 width 和 height 为画布尺寸，public.width 和 public.height 为拼图块尺寸。
- 原有 Layer 和 Builder 接口仍可用。New 创建时自动执行 Config.Validate。ForceStrict 是显式选项，要求设置 HardRejectScore、启用浏览器、按下事件和重放检查，拒绝无感模式、异常轨迹及取消手势。校准时不要假定示例分数适用于生产。老调用未开启 ForceStrict 时保留原有评分策略。

## 3. 发题、校验与失败分类

```go
// 发题。sessionKey、signals 从服务端会话和可信请求上下文获取。
challenge, err := svc.Issue(ctx, antibot.IssueRequest{
    ClientKey: sessionKey, Signals: signals, Capabilities: caps,
})
if err != nil {
    failure := antibot.ClassifyFailure(err)
    // 交给统一错误处理，结束本次请求。
    _ = failure
    return
}
// 仅序列化 challenge。含 id、master、tile、public、width、height 及 JS/PoW 字段。
_ = challenge
```

```go
// 校验。先限制请求体大小，再从 JSON 解码 req。
var req antibot.VerifyRequest
if err := json.NewDecoder(body).Decode(&req); err != nil {
    // 返回参数错误。
    return
}
req.ClientKey, req.Signals = sessionKey, signals
_, err := svc.Verify(ctx, req)
if err != nil {
    failure := antibot.ClassifyFailure(err)
    // 回传可公开的错误分类及倒计时，不返回内部错误或分值。
    _ = failure
    return
}
// 只有此分支更新业务会话中的验证码通过标志。
```

发题与校验绑定同一服务端会话、用途与可信客户端 IP。浏览器不能指定 Session、IP、密钥或风险策略。不要直接将 HTTP 请求体反序列化为 IssueRequest。VerifyRequest 识别 id、answer、trajectory、pow_nonce、browser，ClientKey 和 Signals 不接受 JSON 赋值。上游按 IP 维护活跃题，同一前缀、同一 IP 再次取题会使上一题失效。网关须清洗来源头并传递可信地址。

前端沿用现有 JS 采集和 PoW/JS 处理。master 和 tile 含 data URL 前缀。保持 CSS 显示坐标、拼图按下偏移、轨迹末点及提交坐标与画布一致。失败时返回非 2xx 或由现有适配层转换。上游 JS 识别 error_code 和 retry_after_ms。

| 情况 | error_code | CountFailure | 处理 |
|---|---|---|---|
| 普通答错 | bad_geometry | true | 结束 loading，提示重试，申请新题 |
| 本次错误触发冻结 | locked | true | 按 retry_after_ms 倒计时 |
| 已在冻结或有校验在处理 | locked | false | 等待，不重复计数 |
| 发题或校验限速 | rate_limited | false | 内置存储尽可能返回剩余窗口，缺失时退避 |
| 过期或已消费 | not_found | false | 申请新题 |
| JS、PoW 或轨迹失败 | 各自原有错误码 | false | 不放行，提示用户重新验证 |
| 存储或内部错误 | internal | false | 返回服务异常并告警 |

CountFailure 只表示本次产生了坐标答错事件。组件已记录冻结计数，外部勿再次累计到验证码冻结键。账号锁定另按业务策略决定。Retryable 允许稍后重新验证，不代表自动重发同一请求。冻结期间停止发题与自动重试，结束后最多自动申请一次，所有路径结束 loading。

## 4. 冻结语义

- 只设置 FreezeThreshold: 5 即启用 60 秒固定窗口。第一次答错开始计时，后续错误不延长窗口。前五次不写冻结键，第六次冻结，清空窗口计数。按后续各轮升级为 15 秒、30 秒、60 秒、300 秒，最后一级封顶。其他独立限流和高风险加验仍然生效。
- 按需覆盖 FreezeWindow、FreezeLevelTTL 和 FreezeTTLs。等级默认从最近一次触发起保留 24 小时。只设置自定义时间且阈值为零时首次答错即冻结。所有冻结配置均为零时沿用旧版 2、5、15、60、300 秒策略。
- 成功通过风险评估后，组件在校验锁归属的原子操作中清除本轮计数与等级。异常释放锁、失效请求及低分拒绝不清零。独立风险、全局失败和挑战版本记录保留。自定义存储必须实现 FreezeStore 的原子语义。
- 建议新策略切换时使用独立版本前缀，避免旧实例同时写入相同键。上线和回滚均需处理在途挑战失效，禁止修改 SDK 私有键。

## 5. 业务 MR 收敛与验收

确认三条链路引用新版后，可移除独立 v9 连接池、重复的图片缩放及拼图生成、业务层冻结 Lua 和私有键清理。素材 RPC、配置中心加载、可信 IP 解析、会话标志、业务错误码和国际化仍由 Portal 负责。登录锁定、短信与邮件配额和测试开关单独验收。

在 v2 目录运行 go test ./... 和 go vet ./...。REDIS_ADDR 指向隔离测试实例时启用 Redis 测试，REDIS_SENTINEL_ADDR 可额外指定监控 captcha-test 主节点的测试 Sentinel。不要指向生产实例。运行 node --test antibot/client/antibot-client.test.mjs 检查前端 SDK。

内网验收覆盖登录、注册、找回密码，检查真实素材、浏览器缩放、鼠标触屏、一次性消费、跨用途隔离、失败计数、冻结倒计时及 Redis 故障恢复。Redis 和 Sentinel 本地测试不包含主从切换。原漏洞需在实际部署环境完成复测。
