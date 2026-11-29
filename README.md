# gRPC 反射暴露策略：服务粒度裁剪与隐藏符号隔离

## 题面

安全组在季度审计里发现 gRPC 网关的反射服务把不该露的东西全露了：内部调试服务出现在对外列表里，外部工具能直接列出并调用内部方法，字段描述符也一起漏了出去；更麻烦的是策略热更新期间，同一个响应里一半按旧策略裁剪、一半按新策略裁剪，审计报告前后矛盾。请在模块路径 gsb/batch53-go-safety-b-18 的 reflection_exposure_policy.go 里把 ServiceInfo 这套暴露策略补齐，类型名 ServiceInfo，包名 task，对外签名保持不变：Register(si ServiceInfo) error、SetPolicy(svc string, pol Policy) error、PolicyFor(svc string) (Policy, error)、Filter(si ServiceInfo, pol Policy) (ServiceInfo, error)、List(pkg string) ([]ServiceInfo, error)、Resolve(sym string) (ServiceInfo, bool)、Explain(si ServiceInfo) (string, error)、Snapshot() (PolicyState, error)、Restore(st PolicyState) error、WithMaxServices(n int) Option、Configure(opts ...Option) error、Reset()、Len() int。

需要落实的行为：

1) Register 先把服务名去掉首尾空白：为空返回 ErrEmptyName，同名重复返回 ErrDuplicateService，注册数达到上限返回 ErrServiceLimit；超限必须拒绝注册，不允许静默丢弃旧条目。

2) 单个服务的方法数超过 64 返回 ErrTooManyMethods，描述符字节数超过 1024 返回 ErrDescriptorTooLarge；两个上限都按当前配置判定，描述符按字节计数。

3) Register 保存方法列表、内部标记与描述符的副本，调用方之后改动传入的结构体不得影响注册表里的内容。

4) SetPolicy 的版本号必须严格递增，相等或更旧返回 ErrStalePolicy；键既不是已注册服务、也不是任何已注册服务的包前缀时返回 ErrUnknownService。

5) PolicyFor 先取服务级策略，没有再取该服务所属包的包级策略，两者都没有时返回 ErrNoPolicy，不允许返回零值策略冒充已配置。

6) Filter 返回副本且不改动注册表：Expose 为假时把服务标记为内部并清空方法；Expose 为真时剔除内部方法以及 HiddenMethods 里列出的方法。

7) List 按包过滤并按服务名升序返回，有效策略不可见的服务整条排除，返回的每个服务都已按策略裁剪过方法。

8) Resolve 同时支持服务全名与方法全名：不可见服务、内部方法、以及被策略隐藏的方法都解析不到并返回 false，不允许绕过策略直接命中。

9) Explain 输出固定文本 service=<服务名> package=<包名> methods=<方法数> internal=<true 或 false>，字段顺序与空格固定。

10) 策略热更新必须原子换代：并发 Filter 与 SetPolicy 时每次过滤只看到同一个版本，不能出现一半旧一半新的结果；Snapshot 保存服务、策略与版本号，Restore 原子替换，空名称、重复服务名或负版本返回 ErrBadState 且不动现有状态。

11) 嵌套消息类型经父符号可达性间接暴露的问题：描述符里带点号的嵌套符号不得借父服务符号解析出来，父符号只代表服务本身。

12) 包名策略继承：以 v1alpha 结尾的包在缺失自身策略时继承同名 v1 包的策略；包名为空的服务只认服务级策略，不参与任何包级匹配。

硬约束：服务数、方法数与描述符字节数是硬上限，超限一律拒绝注册；策略换代与快照恢复都是原子操作，读侧只能看到某一代的完整视图。同一进程内多个调用方并发注册、查询与过滤时，不允许出现半更新状态。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、跳过或按固定输入写死；并发与恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-b-18`
- 实现文件：`reflection_exposure_policy.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`ServiceInfo`
