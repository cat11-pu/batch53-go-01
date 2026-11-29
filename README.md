# batch53-go-safety-d-25 / hotplug_policy_binder

模块路径 `gsb/batch53-go-safety-d-25`，包名 `task`，实现文件 `hotplug_policy_binder.go`，对外类型 `DeviceEvent`（绑定器类型 `Binder`）。

<!-- PROMPT-START -->
机房换过一批 USB 外设之后，热插拔策略开始出错：同一块键盘连续插入两次，第二次被当成新设备又占了一个绑定名额，旧绑定还挂着；运维从待定队列里取走几台设备后，剩下设备绑到的槽位出现空档，配置和实际设备对不上；还有一次移除事件比插入事件先到，设备已经拔走，绑定却一直没释放。请把这条热插拔策略绑定链路补齐，模块路径 gsb/batch53-go-safety-d-25，实现文件 hotplug_policy_binder.go，包名 task，核心类型 DeviceEvent，绑定器类型 Binder。

对外签名固定为：NewBinder(cfg Config) *Binder、Bind(class string, rule Rule) error、Observe(ev DeviceEvent) error、Apply(devPath string) (Binding, error)、Detach(devPath string, at time.Time) error、Pending(class string) []DeviceEvent、Drain(class string, n int) []DeviceEvent、Explain(devPath string) string、Binding(devPath string) (Binding, bool)、Stats() Status、Reset() error、Close() error。

要处理的具体故障与边界：

（1）Bind 按设备类登记规则：类名为空或动作不认识返回 ErrBadRule，同一类下选择器与动作完全相同的规则返回 ErrDuplicateRule；失败时已有规则不动。Explain 对没有绑定的设备返回 unbound，对有排队事件的设备返回 pending，对已绑定设备返回 bound to 加槽位名。

（2）Observe 校验事件：动作只认 add 与 remove，路径、类名为空或序号为 0 一律 ErrBadEvent，不产生任何排队或计数。

（3）同一设备的同一序号重复到达按幂等处理：内容相同直接返回 nil 并只记一次重复计数，不重复排队；序号落后于该设备已经应用的序号返回 ErrStaleEvent，不得回退状态。

（4）待定队列按设备类分开，条数以 PendingLimit 为上限：超限时丢弃该类最旧的一条并累加丢弃计数，新事件仍然入队，不能把整批事件拒掉。

（5）Drain 按入队顺序取走某类前 n 条并返回，n 不为正返回空，n 超过剩余条数时全部取走；只动指定类的队列，其他类的一条都不能少。

（6）Apply 取该设备最旧的一条排队 add 事件，按显式序号、序列号、型号、厂商、类默认的顺序匹配规则，命中层级最高的一条生效；同级里拒绝规则优先于绑定规则。

（7）拒绝规则命中时消费掉这条排队事件、累加拒绝计数并返回 ErrRejected；一条规则都没命中返回 ErrNoMatch，事件必须留在队列里等下一次匹配，不能悄悄丢掉。

（8）设备已经绑定时再 Apply 返回 ErrAlreadyBound，绑定表满时返回 ErrQuotaFull，这两种情况都不消费排队事件，也不改动已有绑定。

（9）Detach 释放绑定与它占用的名额，累加释放计数；设备本来没绑定返回 ErrNotBound，不得凭空造出一条释放记录。

（10）收到 remove 事件时立即释放该设备的绑定与名额，累加释放计数，并让这类设备的后续 add 从现在算起。

（11）同一序列号的设备被拔出又重新插入时，旧的绑定不能被带进新的一次插入，重新插入必须重新走匹配与名额校验，不能直接继承拔出前的槽位。

（12）待定队列丢过件之后，按 Drain 顺序取到的绑定不能出现空档：拿到的每条事件都要能正常走完匹配，被丢掉的那几条不能在绑定表里留下占位。

硬约束有两类。其一是并发与原子性：同一设备的添加与移除必须按序号串行处理，不同设备之间可以并行，同一设备被多个协程同时 Apply 只能绑成一次。其二是容量上限：待定队列与绑定表都是硬上限，超限按上面的规则丢弃或拒绝，不能靠覆盖已有条目腾地方。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启后的状态自行验证；只做本地实现，不依赖外部命令或第三方库。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_hotplug_policy_binder_test.go`，通过模块路径导入被测包，只使用标准库。
