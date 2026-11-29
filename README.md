# 任务链节点的前置门禁、分支锁定与放弃回退的状态机

## 题面

周四下午版本热更之后，客服连续收到任务链投诉：有玩家前置护送还没做完，就直接接到了后续的讨伐节点；有玩家的击杀计数在一分钟内翻了一倍，只因为客户端网络抖动把同一份进度包重发了两次；还有玩家放弃任务后重新接取，计数器没有归零，刚接就显示完成；最离谱的一位选完分支甲，分支乙的后续节点依然亮着可接。策划对着任务表核了一晚上，确认节点定义本身没错，问题出在推进这一段：前置校验、事件去重、分支锁定和放弃回退全部挤在一个结构里，谁都没把状态迁移的顺序讲清楚。

需要处理的是模块 gsb/batch53-go-game-a-07 下的 quest_chain_fsm.go，包名 task，核心类型 QuestChain，节点运行视图是 QuestChainState，节点状态只有 locked、active、completed、abandoned 四种。对外契约如下，签名不得改动：

```go
func NewQuestChain(def ChainDef) *QuestChain
func (c *QuestChain) Accept(quest QuestID, now int64) error
func (c *QuestChain) Advance(quest QuestID, evt ProgressEvent) (QuestState, error)
func (c *QuestChain) Choose(quest QuestID, branch BranchID) error
func (c *QuestChain) Abandon(quest QuestID) error
func (c *QuestChain) Complete(quest QuestID) (Reward, error)
func (c *QuestChain) State(quest QuestID) QuestState
func (c *QuestChain) Counters(quest QuestID) map[string]int64
func (c *QuestChain) Branches(quest QuestID) []BranchID
func (c *QuestChain) StableNode(quest QuestID) QuestID
func (c *QuestChain) Upgrade(def ChainDef) error
func (c *QuestChain) Version() int
func (c *QuestChain) Progress(quest QuestID) QuestChainState
```

需要落地的行为与边界共十二条：

一、Accept 只接受定义内且前置节点全部 completed 的节点；未知节点返回 ErrQuestUnknown，前置不满足返回 ErrQuestLocked，状态不得变化。
二、已处于 active 的节点重复 Accept 返回 ErrQuestActive；被放弃过的节点允许重新 Accept，并且从零开始累积。
三、Advance 只对 active 节点生效，对 locked 或 abandoned 节点上报进度返回 ErrQuestLocked，计数器一条都不许写。
四、进度按计数器名累加，Need 全部达标时节点转为 completed 并返回该状态，否则保持 active。
五、带分支的节点必须先 Choose，未选分支就上报进度返回 ErrBranchRequired，进度不落地。
六、分支选定即锁定，改选其他分支返回 ErrBranchLocked，未知分支返回 ErrBranchUnknown 且不锁定任何分支。
七、只有被选中分支的后继节点可以被 Accept，另一条分支的后继即使前置已完成也必须返回 ErrQuestLocked。
八、Complete 在节点未完成时返回 ErrNotCompletable，奖励重复发放返回 ErrRewardGranted，同一节点奖励只发一次。
九、Abandon 只对 active 节点生效，状态转为 abandoned，本节点计数器清零，StableNode 返回最近一个已完成节点。
十、同一进度事件在网络重发下（同序号不同时间戳）只记一次，计数器不因重发增长。
十一、分支锁定后收到另一分支的迟到进度，只做忽略记录，不改变计数器，也不把节点打回未选状态。
十二、完成与放弃在同一 tick 竞争时完成优先，奖励照常发放，放弃请求返回不可放弃；链定义升级后进行中的实例仍按接受时的版本解释，Progress 里的版本号保持旧值。

硬约束：同一节点的推进与放弃可能来自不同协程，状态迁移必须串行且对外可见；进度事件按序号幂等，重复到达不改变计数；定义升级只影响后续 Accept，不重写进行中实例的目标值。验收以 go test ./... 为准，十五条用例必须全过；不得改动、跳过或按固定输入写死；并发上报与升级场景自行验证；只做本地实现，不引入外部依赖。

## 运行方式

在任务包根目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

测试文件位于 `tests/test_quest_chain_fsm_test.go`，与实现同属 `task` 包。

## 模块信息

- 模块路径：`gsb/batch53-go-game-a-07`
- 包名：`task`
- 实现文件：`quest_chain_fsm.go`
- 测试文件：`tests/test_quest_chain_fsm_test.go`
