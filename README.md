# 商店限购：账号层与角色层双计数、预占扣减原子性与周期重置回补

## 故障单：商城折扣开卖后限购额度前后对不上

周五下午商城做限时折扣，客服陆续收到两类工单：一类是「明明额度还剩，买第二件就被拒」，另一类是「换个角色又能买同样的礼包」；运营后台看到的剩余量和玩家实际能买的件数也对不上，刷新一次又变一个数。订单中心复盘后确认，商品限购没有把账号层和角色层分开记账，预占与扣减的时机混在一起，退款与周期重置之后计数继续漂移。相关代码在模块 `gsb/batch53-go-game-a-21` 的 `shop_purchase_limiter.go`，包名 `task`，核心类型 `PurchaseLimit`。

现有入口（包 `task`）：

- `func NewPurchaseLimiter(cfg ShopConfig) *PurchaseLimit`
- `func PeriodFor(kind PeriodKind, at int64) PeriodKey`
- `func (l *PurchaseLimit) Quote(player PlayerID, sku SKU, qty int, now int64) (Quote, error)`
- `func (l *PurchaseLimit) Commit(id QuoteID, now int64) (Receipt, error)`
- `func (l *PurchaseLimit) Refund(id ReceiptID) error`
- `func (l *PurchaseLimit) Remaining(player PlayerID, sku SKU, now int64) int`
- `func (l *PurchaseLimit) Reset(period PeriodKey) int`
- `func (l *PurchaseLimit) Audit(player PlayerID) []PurchaseRecord`
- `func (l *PurchaseLimit) Limit(player PlayerID, sku SKU) (account int, role int)`
- `func (l *PurchaseLimit) Expire(now int64) int`
- `func (l *PurchaseLimit) Snapshot() ShopSnapshot`
- `func (l *PurchaseLimit) Restore(s ShopSnapshot) error`

需要落地的行为与边界：

① 周期键按传入时间点换算成 UTC 文本：日键形如 `2023-11-14`，月键形如 `2023-11`，周键取 ISO 周；`PeriodKind` 为空或未知时返回空键，不做猜测。

② 剩余量取账号层与角色层可用量的较小值：账号层把同一 `Account` 下所有角色的已用与待提交预占合并计算，角色层只算本 `Role`；任一层算出的可用量低于 0 时按 0 计。

③ `Quote` 只校验并占位，不写购买记录：数量必须为正，账号与角色都不能为空，商品必须同时配了账号层限额、角色层限额与单价，否则分别返回 `ErrInvalidInput` 与 `ErrUnknownSKU`。

④ `Quote` 返回的 `Total` 等于单价乘数量，`ExpireAt` 等于 `now` 加配置的 `QuoteTTL`，`Period` 记录预占发生时的周期键；占用期间剩余量立刻减少，但 `Audit` 不出现任何记录。

⑤ 待提交预占条数达到 `MaxPending` 时，新的 `Quote` 直接返回 `ErrTooManyPending`；已有预占提交或过期回收后腾出的名额可以继续预占。

⑥ 可用量不足时 `Quote` 返回 `ErrInsufficientLimit`，不产生占位、不改变剩余量；预占成功但尚未提交的这段时间，并发查询剩余量必须看到一致的数字。

⑦ `Commit` 在同一临界区内扣减账号层与角色层并写收据，收据带预占编号、数量、金额、周期、提交时间；同一预占编号重复提交返回首次收据，不重复扣减也不新增记录。

⑧ 提交时间超过预占的 `ExpireAt` 视为过期，返回 `ErrQuoteExpired` 并回收该预占；回收之后再提交同一预占编号返回 `ErrQuoteNotFound`。

⑨ `Expire` 只清理 `ExpireAt` 小于当前时间的预占并返回清理条数，未到期的预占保持占用；重复调用不产生副作用。

⑩ 退款按收据回补两层用量并把记录标记为已退款，同一收据第二次退款返回 `ErrAlreadyRefunded`，未知收据返回 `ErrReceiptNotFound`；回补量不得超过原扣减。

⑪ 预占跨周期提交时，扣减必须记在预占生成时的周期键上，不得因为提交时间跨日而改记到新周期；退款回补只作用于收据原周期，原周期已被 `Reset` 清空的，回补丢弃且返回成功。

⑫ `Reset` 清除指定周期下的账号层与角色层用量以及该周期的预占，返回被清除的用量记录条数（账号层与角色层各算一条），未知周期返回 0；收据与审计记录不随 `Reset` 删除。

硬约束两条：一是同一玩家的预占、提交、退款、重置必须原子完成，中途不允许出现只扣了一层或只写了一半记录的可见状态；二是 `Snapshot` 与 `Restore` 要跨重启还原两层用量、待提交预占、收据与编号游标，`Restore` 遇到周期类型为空或三张表为 nil 的状态返回 `ErrInvalidSnapshot`。

验收口径：`go test ./...` 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-game-a-21`，源文件 `shop_purchase_limiter.go`，包名 `task`；用例位于 `tests/test_shop_purchase_limiter_test.go`。
