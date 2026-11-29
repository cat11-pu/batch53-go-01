# JWT 算法固定校验：按 kid 解析密钥来源并绑定允许算法族，拒绝 alg=none 与密钥类型混用

周二早上，开放网关的鉴权日志里出现两条异常记录：一条令牌的头部写着没有签名的算法，网关照样放行；另一条把 RSA 公钥当成对称密钥用，头部声明对称算法，验签也通过了。公关团队随后发现，密钥轮换窗口里同一批 kid 的解析抖动，部分请求被随机判为未知密钥，验签失败计数还掉回去了，事后审计拿不出可信的失败次数。

出问题的代码在模块 gsb/batch53-go-safety-b-10，文件 jose_alg_pin_verifier.go，包名 task，核心类型是 TokenHeader，头部解析、算法钉扎、密钥解析与验签都由 Verifier 承担。现有对外契约如下，签名不得改动：

```go
func NewVerifier(pol Policy, opts ...Option) *Verifier
func WithAllowedAlgs(algs []string) Option
func WithMaxKidCache(n int) Option
func (v *Verifier) Parse(token string) (TokenHeader, error)
func (v *Verifier) Pin(h TokenHeader, pol Policy) (TokenHeader, error)
func (v *Verifier) ResolveKey(h TokenHeader, ks KeySource) (Key, error)
func (v *Verifier) Verify(token string, ks KeySource) (Claims, error)
func (v *Verifier) Audit(token string) (Verdict, error)
func (v *Verifier) Snapshot() (VerifyState, error)
func (v *Verifier) Restore(s VerifyState) error
func (v *Verifier) Failures() int
```

故障单要求补齐下面这些行为：

① Parse 把令牌拆成三段 base64url，只解码头部 JSON；段数不足、段非空但解码失败或 JSON 不合法时返回 ErrMalformedToken，签名段允许为空。
② 头部 alg 为空或为 none 时 Pin 返回 ErrAlgNotAllowed，Verdict 侧代码记为 alg-not-allowed，不得进入密钥解析。
③ Pin 要求 alg 落在允许算法集内，集合取 Policy.AllowedAlgs，为空时使用 WithAllowedAlgs 配置的集合，两者都为空则用默认的 HS256 与 RS256。
④ 头部 alg 的大小写写法与 JSON 里重复出现的 alg 键必须确定唯一取舍，不能同时接受两种值。
⑤ ResolveKey 按 kid 在 KeySource 中查找密钥，找不到返回 ErrUnknownKid，签名族与头部不一致返回 ErrKeyAlgMismatch，禁止把公钥当对称密钥用。
⑥ Verify 对 HS256 以 HMAC-SHA256 对 头部.载荷 求摘要，与第三段按原样比较，一致时返回 Claims，字段取自载荷的 sub、iss、aud 与头部的 kid。
⑦ 签名不匹配返回 ErrBadSignature，失败计数加一；验签失败计数只增不减，不能用覆盖式赋值把它改小。
⑧ crit 头声明了未知扩展时，拒绝必须发生在密钥解析与验签之前，返回 ErrAlgNotAllowed 并把原因写进 Verdict。
⑨ 密钥轮换期间旧 kid 保留宽限窗口，窗口内仍能解析出上一版本密钥，窗口外的旧 kid 按 ErrUnknownKid 处理，不得把当前版本一起淘汰。
⑩ Audit 不抛错，只返回 Verdict：算法不允许时 OK 为 false、Code 为 alg-not-allowed；通过时 OK 为 true。Snapshot 给出失败次数与 kid 缓存条目数，Restore 之后 Failures 必须与快照一致。
⑪ 同一 kid 的并发解析需单飞，十六路并发只产生一次查找结果，缓存里只登记一条，单飞过程中不能把半成品密钥发布出去。
⑫ kid 缓存条目超过 WithMaxKidCache 时按最久未使用淘汰，但当前轮换版本不得被淘汰。

硬性约束有三条。并发与原子性：密钥解析单飞、缓存发布与失败计数共用同一份受保护状态，计数器更新必须原子且单调。幂等与顺序：算法裁决、crit 裁决、密钥解析、验签四步顺序固定，前一步不通过不得进入下一步，同一令牌重复验签的结果必须一致。容量上限：允许算法集与 kid 缓存条目数都是硬上限，超出按最久未使用淘汰。

验收口径：go test ./... 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与快照恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-b-10`，包名 `task`。在包目录下依次执行：

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
