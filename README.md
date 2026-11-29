# 观战延迟窗口的事件缓冲、关键事件不可裁剪与延迟档位切换追帧

## 题面

赛事直播的观战延迟在这周连续出问题：新进房间的观众不是从当前画面开始，而是从十几秒前的对局开头看起，弹幕全在问是不是卡了；有观众把延迟从五秒调到一秒之后，中间那段击杀提示直接消失，回放也对不上；缓冲区的内存占用在高峰期一路飙到告警线，进程被系统杀掉；还有观众断线重连回来，同一段团战又完整看了一遍，而刷新页面的观众在后台多出一条游标，两条游标互相追着跑。技术同学把观战流的事件序号和观众游标对了一遍，确认事件本身没有丢，问题在延迟缓冲这一段。

需要处理的是模块 gsb/batch53-go-game-a-09 下的 spectator_delay_buffer.go，包名 task，核心类型 DelayBuffer，缓冲内的帧视图是 SpectatorFrame，观众游标是 CursorInfo。对外契约如下，签名不得改动：

```go
func NewDelayBuffer(cfg DelayConfig) *DelayBuffer
func (b *DelayBuffer) Push(ev SpectateEvent, now int64) error
func (b *DelayBuffer) Poll(viewer ViewerID, now int64) []SpectateEvent
func (b *DelayBuffer) SetDelay(viewer ViewerID, d time.Duration) error
func (b *DelayBuffer) MarkKey(evID EventID) error
func (b *DelayBuffer) Trim(now int64) int
func (b *DelayBuffer) Cursor(viewer ViewerID) CursorInfo
func (b *DelayBuffer) Cursors() []CursorInfo
func (b *DelayBuffer) Leave(viewer ViewerID, now int64) error
func (b *DelayBuffer) Len() int
func (b *DelayBuffer) Bytes() int
func (b *DelayBuffer) Head() int64
func (b *DelayBuffer) Frames() []SpectatorFrame
```

需要落地的行为与边界共十二条：

一、事件序号必须严格递增：小于已收最大序号返回 ErrOutOfOrder，等于则返回 ErrDuplicateEvent，两种情况下缓冲都不写入。
二、Head、Len、Bytes、Frames 如实反映当前直播头序号、事件条数、总字节数与每帧的关键标记和消费计数。
三、观众首次 Poll 自动建立游标，从直播头减去当前延迟的位置开始播放，不回溯更早的事件。
四、Poll 按序号升序返回已经到达播放位置的事件，同一条事件不重复下发，游标随之下移。
五、SetDelay 允许升档和降档，超出 MinDelay 与 MaxDelay 返回 ErrInvalidDelay；降档后下一次 Poll 追帧补齐积压的事件。
六、追帧过程中已标记的关键事件（击杀、结算、掉落）不得被跳过，必须按原序号补发。
七、MarkKey 要求事件存在，未知事件返回 ErrUnknownEvent；标记后该事件不再参与任何裁剪。
八、Trim 只回收已经被全部观众消费且非关键的事件，返回回收条数，未消费事件一条都不能动。
九、缓冲总字节超过 MaxBytes 时只能裁剪可回收事件；一条都裁不动时 Push 返回 ErrBufferFull，并且不写入这条事件。
十、关键事件本身超过缓冲字节上限时，强制保留优先于内存上限，但累计超过上限两倍后必须拒绝继续接收新事件。
十一、观众降档后游标跨过尚未到达的事件序号（序号空洞）时，必须等待空洞补齐，不得跳过空洞之后的任何事件。
十二、同一观众重复 SetDelay 相同值必须无副作用，不重置游标也不重复下发；观众离开后游标保留 CursorTTL 供重连续播，TTL 内重新加入不得产生第二条游标，超时后按新观众从头建立。

硬约束：Push 与 Poll 允许多协程并发，缓冲的字节记账与回收必须原子；游标保留与恢复要能支撑观众重连，重启后同一观众不得重复消费已下发事件；总字节上限与单事件保留之间按强制保留规则裁决。验收以 go test ./... 为准，十五条用例必须全过；不得改动、跳过或按固定输入写死；并发拉取与重连场景自行验证；只做本地实现，不引入外部依赖。

## 运行方式

在任务包根目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

测试文件位于 `tests/test_spectator_delay_buffer_test.go`，与实现同属 `task` 包。

## 模块信息

- 模块路径：`gsb/batch53-go-game-a-09`
- 包名：`task`
- 实现文件：`spectator_delay_buffer.go`
- 测试文件：`tests/test_spectator_delay_buffer_test.go`
