# batch53-go-safety-d-23 / package_signature_verifier

模块路径 `gsb/batch53-go-safety-d-23`，包名 `task`，实现文件 `package_signature_verifier.go`，对外类型 `SignedArchive`（校验器类型 `Verifier`）。

<!-- PROMPT-START -->
内部软件仓库上线包签名校验后的第一周就出了三件事：同一个安装包在相隔几秒的两次下载里，一次判为可信、一次判为签名无效，重试几次又恢复正常；另一个包被人塞进了两个额外文件，成员清单上没有列，校验仍然放行；还有一次两名只建立了边缘信任的发布者联合签名，被当成了与完全信任等效的结果。请把这条归档签名校验链路补齐，模块路径 gsb/batch53-go-safety-d-23，实现文件 package_signature_verifier.go，包名 task，核心类型 SignedArchive，校验器类型 Verifier。

对外签名固定为：NewVerifier(cfg Config) *Verifier、Keyring(keys []TrustedKey) (uint64, error)、Load(a SignedArchive) (Meta, error)、Verify(a SignedArchive) (Verdict, error)、Revoke(fpr string, at time.Time) error、Cached(digest string) (Verdict, bool)、Explain(digest string) []Check、Stats() Stats、Epoch() uint64、Reset() error、Close() error。

要处理的具体故障与边界：

（1）Keyring 校验后整组替换：指纹为空或信任级别不认识返回 ErrBadKey，同一批里重复指纹返回 ErrDuplicateKey，条数超过 MaxKeys 返回 ErrKeyringFull；失败时旧密钥环与纪元都不动。成功替换推进纪元，首次为 1，并把新纪元返回给调用方。

（2）Load 读出的元数据要带上归档路径、摘要、成员与载荷字节数；缺摘要、成员为空、载荷为空一律 ErrBadArchive；返回的成员切片必须是副本，调用方改动不能影响后续校验。

（3）Verify 遇到没有任何签名的归档返回 ErrUnsigned，并计入拒绝计数。

（4）每个签名者必须已经在密钥环里，否则 ErrUnknownKey；签名自带的摘要必须等于归档摘要，否则 ErrDigestMismatch。

（5）吊销优先于信任级别：签名者已被吊销时，哪怕本来是完全信任也返回 ErrRevoked，不允许靠信任级别绕过。

（6）信任判定要求至少一名完全信任签名者；边缘信任签名者只有在数量达到 Threshold 时才计入，未达阈值返回 ErrUntrusted；计入之后总数仍不足 MinSignatures 的返回 ErrTooFewSignatures。

（7）同一指纹的多份签名只算一个签名者，Verdict 里的 Signers 按指纹升序返回，不能按签名出现的先后。

（8）通过与否决的结论都按归档摘要缓存，缓存键包含当前密钥环纪元；Cached 只返回当前纪元的结果，命中时不再重算，Stats 分别累计真正校验次数、拒绝次数与缓存命中次数；Explain 返回最近一次校验的步骤清单，没校验过的摘要返回空。

（9）同一份归档被多个协程同时校验时只能真正算一次，其余请求拿到同一份结论并计入缓存命中，不能各算各的。

（10）Revoke 推进纪元并让缓存整体失效，重复吊销同一指纹幂等且不报错，吊销不在密钥环里的指纹返回 ErrUnknownKey；每次成功载入密钥环同样推进纪元。

（11）归档附带成员清单时，清单必须与归档成员逐条对上，清单遗漏了归档里的成员按清单不完整拒绝；归档没有附带清单时跳过这一步，不能凭成员数猜。

（12）吊销与缓存命中的先后必须成立：吊销之前算出的可信结论，在吊销之后不得再被当成有效结论使用，哪怕它刚刚才写进缓存。

硬约束有两类。其一是并发与原子性：密钥环替换、吊销与缓存写入必须在同一把锁的保护下完成，并发校验同一摘要只能产生一次真实计算，缓存里的结论必须与写入时的纪元一致。其二是容量上限：密钥环条数以 MaxKeys 为硬上限，超限整批拒绝而不是截断。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启后的状态自行验证；只做本地实现，不依赖外部命令或第三方库。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_package_signature_verifier_test.go`，通过模块路径导入被测包，只使用标准库。
