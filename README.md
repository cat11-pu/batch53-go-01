# ClientHello SNI 的三级路由匹配与热重载

## 题面

线上灰度之后，接入层把同一个域名的握手分到了两台不同源站：api.example.com 明明配了精确规则，却被一个更宽松的通配规则抢走，证书域名对不上，客户端成批报错；另一台机器上一份新规则集只加载了一半，一部分握手拿到空目标直接掉线。要把 gsb/batch53-go-safety-c-19 里 sni_route_matcher.go 的 RouteTarget 补齐，调用方按这些签名使用：NewMatcher(cfg RouteLimits) *Matcher、AddRule(pattern string, target Backend) error、Remove(pattern string) bool、Match(sni string) (Backend, bool)、Lookup(pattern string) (Backend, bool)、Reload(rules []RouteRule) error、SetDefault(target Backend) error、Default() (Backend, bool)、Snapshot() ([]RouteRule, error)、Restore(rules []RouteRule) error。

需要落地的行为：

1) Backend 的 ID 与 Address 任一为空视为无效目标，AddRule 与 SetDefault 返回 ErrBadTarget，不入表，也不影响已有的默认后端；TLS13 字段只影响握手参数，不参与匹配与优先级。
2) pattern 为空、首尾带点号、含空标签、通配符不在最左标签或出现两次以上，一律返回 ErrBadPattern；标签数超过 MaxLabels 或长度超过 MaxPatternLen 同样拒绝；规则数达到 MaxRules 时报 ErrTooManyRules。
3) 同一个 pattern 再次绑定同一个后端属于幂等操作，直接返回 nil 且条数不变；绑定到另一个后端返回 ErrPatternConflict，原绑定保持不变。
4) 匹配顺序固定为精确匹配优先，其次是最长通配（比较标签数），最后是默认后端；精确命中时不得被通配覆盖。
5) 通配规则 *.example.com 只吃掉一个标签，SNI 的标签数必须与规则一致才参与比较；通配不得跨越点号。
6) 参与匹配前 SNI 先统一转小写并去掉末尾点号，因此大小写混写与带末尾点号的写法落到同一条规则。
7) 空串、含空白字符或含斜杠的 SNI 视为不可路由，即使已经设置默认后端也返回 false。
8) Remove 删除成功返回 true，pattern 不存在返回 false；删除后该名字回落到默认后端，未设置默认时 Match 返回 false；被删掉的 pattern 不得在下一次匹配里继续命中，重复删除也不会动默认后端。
9) Reload 先整体校验再原子替换：任一条规则非法或 pattern 重复返回错误，读方在替换期间看到的要么是旧集要么是新集；校验失败时旧规则集必须完整可用。
10) Snapshot 按 pattern 升序返回规则副本，修改副本不得影响表内状态；Restore 重新校验每条规则和重复 pattern，任一不符返回 ErrBadSnapshot 并保留当前规则集。
11) Lookup 只查表内已存的 pattern，不做通配或默认回落；Rules 返回与 Snapshot 同序的规则列表，Wildcards 统计带通配的规则条数。

硬约束：Match 与 Reload 会被多个握手协程同时调用，替换必须一次性完成，任何一次 Match 都不能读到半张表或空后端；通配标签数、pattern 长度和规则条数都有硬上限，重复 AddRule 不得靠追加条目绕过上限；默认后端与规则集分开保存，替换规则集不得顺手清掉默认后端。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发替换自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-c-19`
- 实现文件：`sni_route_matcher.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`RouteTarget`
