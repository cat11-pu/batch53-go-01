# 模板注入转义：按 HTML、属性、JS 与 URL 上下文选择转义器并阻止未转义插值进入可执行位置

周一上午十点，商家后台的详情页模板陆续上线，运营反馈了两件事：带尖括号的商品标题在推荐位直接白屏，页面上出现了不该执行的脚本片段；另一条投放渠道里同一份模板却把价格显示成 &amp;lt;199 这样的双层转义乱码。安全组复盘后确认，页面生成环节把正文、标签属性、脚本块和链接地址当成同一种情况处理，上下文的判定与转义结果都没有真正落地，攻击者只要在商品标题里塞一段闭合脚本标签就能穿过整条链路。

出问题的代码在模块 gsb/batch53-go-safety-b-06，文件 template_context_escaper.go，包名 task，核心类型是 TemplateAction，编译、上下文推断与转义都由 Escaper 承担。现有对外契约如下，签名不得改动：

```go
func NewEscaper(opts ...Option) *Escaper
func WithMaxDepth(n int) Option
func (e *Escaper) Parse(src string) ([]TemplateAction, error)
func (e *Escaper) Context(acts []TemplateAction) ([]TemplateAction, error)
func (e *Escaper) Escape(a TemplateAction, ctx Kind) (TemplateAction, error)
func (e *Escaper) Audit(acts []TemplateAction) (Verdict, error)
func (e *Escaper) Render(acts []TemplateAction, data map[string]any) (string, error)
func (e *Escaper) Snapshot() (CompileState, error)
func (e *Escaper) Restore(s CompileState) error
func (e *Escaper) Compile(key, src string) ([]TemplateAction, error)
func (e *Escaper) Cached(key string) (CompileState, bool)
func (e *Escaper) KindString(k Kind) string
```

故障单要求补齐下面这些行为：

① Parse 把源串拆成有序节点，标签、正文与 {{key}} 占位各自成节点，Index 从 0 连续递增，Raw 保存原始片段。
② 占位缺少闭合时 Parse 返回 ErrUnclosedAction，已经拆出的节点必须随错误一起返回，不得丢弃。
③ Context 依据节点处于标签内、属性引号内还是正文位置改写 Kind，属性位置的占位得到 KindAttr。
④ Escape 在正文上下文把 & < > " ' 转成命名实体，返回节点的 Body 是转义结果，Raw 保持原文。
⑤ 属性上下文里双引号输出 &#34;、单引号输出 &#39;，其余字符按正文规则处理。
⑥ 脚本上下文把 < > & 写成 \x3c \x3e \x26 这四个字符的字面序列，防止闭合标签被打断。
⑦ 链接上下文按百分号编码，除字母数字与 -._~/ 之外的字节一律编成两位十六进制。
⑧ 链接值以 javascript: 或 data: 开头时 Escape 返回 ErrUnsafeScheme 且不产生 Body；大小写混写、中间夹空白的写法同样按危险地址处理。
⑨ HTML 注释内的占位按正文处理，脚本块内字符串字面量里出现的尖括号不得把上下文切回标签态。
⑩ 自闭合标签结束后上下文立即回退到正文态，不能把后面的正文当成属性内容。
⑪ Render 按节点顺序拼接：Key 非空的节点取 data 里的值并按该节点 Kind 转义后输出，Key 为空输出 Raw，缺键返回 ErrUnknownKey；单次输出超过 8192 字节返回 ErrBytesExceeded，已经拼出的前缀一并返回。
⑫ Audit 遇到脚本态却没有标记已转义的占位节点时返回 OK 为 false、Code 为 unescaped-script、Count 记问题节点数；全部干净时 OK 为 true、Count 为 0。KindString 对每个 Kind 常量返回固定小写名，未知取值返回 unknown。

硬性约束有三条。并发与缓存：Compile 按模板键原子缓存编译结果，同一键的并发调用只能产生一份产物且结果完全一致，缓存命中仍然要重跑上下文校验，Cached 只做只读查询，返回该键的编译快照（含累计字节与节点），不得顺手改写状态。状态与恢复：Snapshot 必须给出当前深度、累计字节与节点快照，Restore 接受该快照之后 Cached 与 Audit 的行为要和恢复前一致。预算：嵌套深度上限由 WithMaxDepth 决定，默认 8，超限在越界节点处返回 ErrDepthExceeded，已完成节点保留在返回结果里。

验收口径：go test ./... 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与快照恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-b-06`，包名 `task`。在包目录下依次执行：

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
