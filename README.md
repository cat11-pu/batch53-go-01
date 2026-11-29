# WebSocket 升级前的 Origin 裁决与子协议协商

## 题面

消息推送网关对外开放 WebSocket 升级接口后，安全组连着收到三张单：有人用脚本伪造 Origin 冒充浏览器接入，绕过前端域名白名单；同一条连接在压测里被连续升级两次，响应头写了两遍，客户端直接断开；还有客户端把子协议列表拉得很长，协商逻辑取错了一项，前端降级到不支持的协议后消息全丢。请在模块路径 gsb/batch53-go-safety-b-19 的 ws_origin_handshake_gate.go 里把 Handshake 这套校验组件补齐，类型名 Handshake，包名 task，对外签名保持不变：Parse(h http.Header) (Handshake, error)、CheckOrigin(h Handshake, allow Set) (Verdict, error)、NegotiateProto(h Handshake, sups []string) (string, error)、Accept(h Handshake) (http.Header, error)、Audit(h Handshake) (Verdict, error)、Snapshot() (ConnState, error)、Restore(st ConnState) error、WithMaxProtoLen(n int) Option、WithMaxConns(n int) Option、Configure(opts ...Option) error、Reset()、Live() int。

需要落实的行为：

1) Parse 要求 Upgrade 头包含 websocket、Connection 头包含 upgrade 令牌，否则返回 ErrNotUpgrade；缺 Sec-WebSocket-Key 返回 ErrNoKey，key 不是 16 字节的 base64 返回 ErrBadKey。

2) Parse 把 Origin、Host 与子协议列表放进 Handshake；子协议按逗号拆分并去掉两端空白，空项丢弃；连接号由调用方在结果上填写，Parse 不生成。

3) CheckOrigin 遇到 Origin 为空返回 OK 为假、Reason 带上 ReasonNoOrigin，缺失 Origin 不得当成通配放行。

4) CheckOrigin 做精确匹配：scheme 必须一致，主机名大小写不敏感；允许项后面追加子域、路径或不同 scheme 都不算命中，Reason 带上 ReasonOriginDenied。

5) Origin 为 null 或者一个请求里出现多个 Origin 值时一律拒绝，按拒绝位记录，不得回退到空 Origin 分支。

6) 默认端口显式写出与省略视为等价：https 与 443、http 与 80 配对时按同一来源处理，其余端口必须参与比较。

7) NegotiateProto 取客户端列表与服务端支持列表的交集，返回客户端顺序里第一个命中的；无交集返回 ErrProtoMismatch，客户端没有提供子协议返回 ErrNoProto。

8) 子协议列表的匹配顺序以客户端顺序为准，大小写敏感，chat 与 Chat 视为不同协议，服务端顺序不参与裁决。

9) Accept 计算 Sec-WebSocket-Accept，取 key 拼接固定 GUID 后的 SHA1 再 base64；同时回写 Upgrade 为 websocket、Connection 为 Upgrade。

10) 同一连接只允许一次成功升级，重复 Accept 返回 ErrAlreadyAccepted 且不返回任何响应头；并发升级数超过 WithMaxConns 返回 ErrTooManyConns，连接号为空返回 ErrBadConnID。

11) 子协议串长度超过 WithMaxProtoLen 返回 ErrProtoTooLong，Parse 与 Audit 使用同一上限；Audit 把缺 key、key 非法、子协议超长、连接号为空按位或聚合，只有没有任何问题位时 OK 才为真。

12) Snapshot 保存已接受连接号与两项上限；Restore 原子替换全部状态，空连接号、重复连接号或负上限返回 ErrBadState，且不改动现有状态；恢复之后的连接仍要保持已升级状态，重复请求继续被拒绝。

硬约束：同一连接的并发升级、已接受连接的记录与快照必须原子可见，恰好一个调用方拿到成功结果，其余只能拿到拒绝；允许源条目数、子协议串长度与并发升级数是硬上限，超限按拒绝处理并记录原因位，任何一次拒绝都要能通过原因位与审计结果追溯到具体条目。任意时刻 Live 返回的计数必须与已接受集合一致。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、跳过或按固定输入写死；并发与恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-b-19`
- 实现文件：`ws_origin_handshake_gate.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`Handshake`
