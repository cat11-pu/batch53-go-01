# 缓存键规范化：键控维度派生、未键控头剥离与租户隔离

## 题面

内容站点接入共享 CDN 后，运维在同一天收到三张单：营销页把带跟踪参数的链接投出去，缓存命中率从九成掉到两成；攻击者往请求里塞了一个无关的调试头，逼得缓存反复回源，最后把源站压垮；还有两个租户用了同样的路径，A 租户的个性化页面被回给了 B 租户，属于越权泄露。请在模块路径 gsb/batch53-go-safety-b-20 的 cache_key_canonicalizer.go 里把 CacheKey 这套缓存键组件补齐，类型名 CacheKey，包名 task，对外签名保持不变：Derive(req Request) (CacheKey, error)、Canonical(k CacheKey) (string, error)、Vary(k CacheKey, names []string) (CacheKey, error)、VaryList(header string) ([]string, error)、Store(k CacheKey, resp Response) (Verdict, error)、Lookup(k CacheKey) (Response, bool)、Snapshot() (KeyTableState, error)、Restore(st KeyTableState) error、WithMaxKeyBytes(n int) Option、WithMaxEntries(n int) Option、WithMaxBodyBytes(n int) Option、Configure(opts ...Option) error、Reset()、Len() int。

需要落实的行为：

1) Derive 先做校验：租户去空白后为空返回 ErrNoTenant，方法不是 GET 或 HEAD 返回 ErrMethodNotCacheable，路径不以斜杠开头返回 ErrBadPath，查询串无法解析返回 ErrBadQuery。

2) 归一化时方法统一大写、主机名统一小写，查询参数按参数名与值升序重排后重新拼接，同一组参数的不同顺序必须得到同一个键。

3) Canonical 输出固定六段，依次是租户、方法、主机、路径、查询串、维度串，用竖线分隔；没有维度时最后一段写一个短横线。

4) 只有 VaryNames 里列出的头参与维度，请求里其它头一律剥离：只改跟踪头或调试头不得改变键，这是防缓存投毒的核心。

5) Vary 只接受 accept、accept-encoding、accept-language、cookie 四个名字，其它名字返回 ErrVaryNotAllowed；名字统一小写、去重并按字典序排列。

6) 规范化后的键长度超过 MaxKeyBytes（默认 1024，可配置）时，Canonical 与 Store 都返回 ErrKeyTooLong，不允许截断后再用。

7) Store 先到先得：同一个键第二次写入返回 Stored 为假、Reason 为 exists，不覆盖既有值；Lookup 读到的始终是首次写入的响应，并刷新该键的最近使用顺序。

8) 单个响应体字节数超过上限（默认 65536）返回 ErrResponseTooLarge；条目数达到上限时按最近最少使用淘汰，Verdict.Evicted 列出被淘汰的键，正在写入的键不得被自己挤掉。

9) 租户命名空间隔离：不同租户即使路径与查询完全相同也得到不同的键，Lookup 不跨租户命中；并发写同一个键只有一个调用方成功，其余只能拿到已存在的结果，快照保存条目与使用水位，Restore 原子替换，空键、重复键或负上限返回 ErrBadState 且不改动现有状态。

10) 查询参数重复键与空值参数参与排序时保持稳定：同一个参数出现多次按值升序排列，空值参数保留占位，不得被丢掉或合并。

11) Vary 头的大小写与逗号分隔空白需要按 HTTP 语义归一：逗号两侧空白忽略，名字大小写不敏感，重复项只保留一份。

12) 同名 cookie 在多域下的键归属按请求主机区分：不同主机下的同名 cookie 属于不同维度值，不能互相命中。

硬约束：同一键的并发写入、读侧刷新与快照必须原子可见，读到的只能是写入前或写入后的完整响应；键字节、条目数与单响应字节都是硬上限，超限按上面的错误码拒绝；租户维度必须参与键的每一个组成部分，不允许只挂在后缀上。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、跳过或按固定输入写死；并发与恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-b-20`
- 实现文件：`cache_key_canonicalizer.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`CacheKey`
