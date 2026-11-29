拍卖行在周二例行维护后连续收到两笔资损投诉。这批装备来自上周的跨服对局，拍卖行是游戏内唯一的价格发现场所，任何一笔错账都会直接改变对局收益。一名玩家撤掉了同一件装备的买单，系统却仍按撤单前的数量给他记了一笔成交，背包里多出一件没有付钱的货；另一名玩家在同一价位先后挂了两笔卖单，次高价买单成交时先挂的那笔没有优先出簿，后挂的反而先被吃掉。运营拉出对账明细后发现，问题集中在 gsb/batch53-go-game-a-16 的 auction_order_matcher.go，包名 task，类型 AuctionOrder 所在的订单簿 OrderBook 上。请按下面的契约把这本订单簿的挂单、撮合、撤单与落账补齐，只做本地实现，全部使用标准库。

关键签名保持逐字一致：
NewOrderBook(item ItemID) *OrderBook
(b *OrderBook) Place(order Order) (OrderID, error)
(b *OrderBook) Cancel(id OrderID, player PlayerID) error
(b *OrderBook) Match(now UnixMilli, limit int) []Trade
(b *OrderBook) Best() (bid Bid, ask Ask, ok bool)
(b *OrderBook) Depth(n int) DepthView
(b *OrderBook) Settle(id TradeID) error
(b *OrderBook) Remaining(id OrderID) (int64, bool)
(b *OrderBook) OpenOrders(player PlayerID) []OrderID
(b *OrderBook) Pending() int
(b *OrderBook) Settled() int

行为与边界：
一、挂单方向只接受 SideBuy 与 SideSell，其余取值返回 ErrInvalidSide，且不得入簿。
二、成功挂单返回非空 OrderID，剩余量等于下单数量，OpenOrders 能按玩家查到；撤单之后该单不再出现在任何查询里。
三、价格小于等于零返回 ErrInvalidPrice，数量小于等于零返回 ErrInvalidQty，两种情况都不得留下半条记录。
四、每件物品一本独立订单簿，不同物品的挂单、最优报价与深度互不影响。
五、Best 返回最高买价与最低卖价；只有买卖两侧都存在可成交挂单时 ok 才为真，单边有挂单时该侧报价仍要正确填出。Bid 与 Ask 的 Qty 是该价位的可成交总量，Orders 是该价位上的挂单笔数。
六、Match 按价格优先、同价按下单时刻再按下单序号撮合，成交价取先挂单一方的价格，买卖双方与订单标识都要写进 Trade。
七、同一订单可以多次部分成交，剩余数量继续留在簿上并保持原来的时间优先级，不因部分成交被排到队尾。
八、撤单只回收剩余数量，已成交部分不得回退；对他人订单撤单返回 ErrNotOrderOwner，对不存在或已完全成交的订单返回 ErrOrderNotFound。
九、成交落账按成交 ID 幂等：重复 Settle 返回成功且已落账笔数不增加，未知成交 ID 返回 ErrUnknownTrade。
十、单轮 Match 最多产生 MaxTradesPerMatch 笔成交，超出部分留在簿上等下一轮；同一玩家未成交挂单数不得超过 MaxOpenOrdersPerPlayer，单边挂单数不得超过 MaxOpenOrdersPerSide，超限分别返回 ErrPlayerLimit 与 ErrSideCapacity。
十一、撤单与撮合要在同一临界区完成状态迁移：同一订单不允许既被撤销又产生成交，也不允许出现半成交半撤销的中间态；两者在同一时刻竞争时以先进入临界区者为准，冻结占用按最终状态回滚或落账。同玩家买卖单相遇时按自成交规则处理，不能让同一玩家既付又收导致对账错乱。

硬约束：挂单、撤单、撮合必须并发安全，十六个协程同时下单时订单号不得重复、深度汇总必须自洽；成交落账必须幂等且与先后顺序无关；容量上限与单轮成交预算必须严格生效，不得为了通过用例放宽。

验收：go test ./... 的 15 条用例必须全部通过，不得修改测试、不得跳过、不得针对固定输入写死；并发与重复落账自行验证；只提交本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-16`
- 主文件：`auction_order_matcher.go`
- 包名：`task`
- 测试入口：`tests/test_auction_order_matcher_test.go`（同样是 `package task`，通过 `impl "gsb/batch53-go-game-a-16"` 导入被测包）
