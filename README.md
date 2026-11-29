# 临时文件账本与真实目录对不上

## 题面

一次发布后，临时目录的清理任务连续三天报出互相矛盾的结论：有的条目按名字猜出来就删，把同目录里别人正在写的文件一起删了；有的文件创建后被换成指向别处的链接，回读校验却仍然通过；扫描时把属主已经被外部改掉的条目一起清走，业务方第二天找不到现场；目录里的名字数超过约定上限后创建还在继续，最后把挂载点写满。

问题落在 `gsb/batch53-go-safety-d-13` 的 `secure_temp_entry_creator.go`，包名 `task`，条目结构 `TempEntry`，创建器 `Creator`，配置 `Config` 含 MaxNames、RetryBudget 与 TTL，统计结构 `Stats`。请按下列约定修正行为：

func NewCreator(cfg Config) *Creator
func (c *Creator) Create(dir string, n int) ([]TempEntry, error)
func (c *Creator) CreateDir(dir string, n int) ([]TempEntry, error)
func (c *Creator) Reverify(e TempEntry) error
func (c *Creator) Close(e TempEntry) error
func (c *Creator) CloseAll(dir string) (int, error)
func (c *Creator) Sweep(now time.Time) []TempEntry
func (c *Creator) Adopt(e TempEntry, owner string) error
func (c *Creator) Names(dir string) int
func (c *Creator) Lookup(path string) (TempEntry, bool)
func (c *Creator) Stats() Stats

行为清单：

1. Create 在 dir 下独占创建 n 个权限 0600 的临时文件，名字取自加密随机源；目录为空返回 ErrInvalidDir，n 非正返回 ErrInvalidCount；创建后立即回读设备号、inode、属主与权限，任一不符就删除重来，重试超过 RetryBudget 返回 ErrRetryExhausted。
2. 回读核对期间目录本身被替换成指向别处的链接时，按身份不符计入同一次重试预算，不能把条目登记到旧目录名下。
3. 每个目录登记的名字数不得超过 MaxNames，超出返回 ErrDirFull；Names 只统计本创建器账本里该目录尚未关闭的条目。
4. CreateDir 创建权限 0700 的临时目录，条目 Dir 为真，名字上限与文件共用同一本账。
5. TempEntry 的 Dev、Ino、UID、Mode、Ctime 全部来自创建后的回读，Path 是完整路径；身份字段没填满的条目不允许登记。
6. Reverify 对已关闭条目返回 ErrEntryClosed，对账本里没有的路径返回 ErrEntryUnknown，路径消失返回 ErrEntryGone，设备号、inode、属主或权限任一变化返回 ErrEntryMismatch。
7. Close 删除磁盘条目并移出账本，重复关闭返回 ErrEntryClosed；删除后同名文件再现不属于本账本。
8. Sweep 只回收账本里超过 TTL 且未关闭的条目，返回被回收条目并把数量累加进 Stats.Swept，先关闭的条目不得重复计数。
9. 清理资格按设备号、inode 与创建时刻三者匹配判断；属主被外部改掉的条目，回验结论与清理资格分别按各自规则给出，不因为回验失败就永久占着目录名额。
10. Adopt 给条目登记归属，owner 为空返回 ErrOwnerInvalid；Lookup 按路径返回条目副本与是否存在标记。
11. Stats 分别累计创建成功数、重试次数、拒绝数与回收数，被拒绝的创建不计入创建数。
12. 创建与账本登记必须原子：并发协程同时 Create 同一目录时名字总数不得超过 MaxNames，超额方拿到 ErrDirFull，不得超发；Sweep 与 Close 同时作用于一条目时只能真正删除一次。

硬约束：账本与磁盘必须一一对应，任何一次成功返回都要有一条可回验的记录，并发下名字数不超过上限；所有计数只增不减且按条目归属，长时间运行不得出现负值或重复回收。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与边界场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-13
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-13`，包名 `task`，实现文件 `secure_temp_entry_creator.go`，测试位于 `tests/test_secure_temp_entry_creator_test.go`。
