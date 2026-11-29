package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput    = errors.New("invalid input")
	ErrAccountUnknown  = errors.New("account unknown")
	ErrAlreadyEnrolled = errors.New("account already enrolled")
	ErrCodeMismatch    = errors.New("code mismatch")
	ErrCodeReplay      = errors.New("code step already used")
	ErrInvalidDrift    = errors.New("invalid drift")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// GuardConfig 是动态口令校验的步长与窗口配置。
type GuardConfig struct {
	Period      time.Duration
	Digits      int
	MaxDrift    int
	WindowSteps int
}

// Generation 描述一次密钥登记或轮换的结果。
type Generation struct {
	AccountID string
	Epoch     int
	Secret    []byte
	CreatedAt time.Time
}

// Verdict 是一次校验的结论。
type Verdict struct {
	Valid      bool
	Step       int64
	Drift      int
	Generation int
}

// TimeStep 持有动态口令校验状态。
type TimeStep struct {
	state *guardState
}

type guardState struct {
	mu sync.Mutex
}

// NewTimeStep 建立校验状态。
func NewTimeStep(cfg GuardConfig) *TimeStep {
	return &TimeStep{state: &guardState{}}
}

// Enroll 为一个账户生成密钥并建立代际。
func (t *TimeStep) Enroll(accountID string, now time.Time) (Generation, error) {
	return Generation{}, errNotImplemented
}

// Verify 校验一次动态口令。
func (t *TimeStep) Verify(accountID, code string, now time.Time) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// UsedSteps 返回某账户在当前代际下已用的步号，升序。
func (t *TimeStep) UsedSteps(accountID string) []int64 {
	return nil
}

// RotateSecret 轮换账户密钥并进入新一代际。
func (t *TimeStep) RotateSecret(accountID string) (Generation, error) {
	return Generation{}, errNotImplemented
}

// SetDrift 设置账户允许的漂移步数。
func (t *TimeStep) SetDrift(accountID string, steps int) error {
	return errNotImplemented
}

// Drift 返回账户当前漂移步数。
func (t *TimeStep) Drift(accountID string) (int, bool) {
	return 0, false
}

// Prune 清理超出保留窗口的已用步并返回清理条数。
func (t *TimeStep) Prune(now time.Time) int {
	return 0
}

// Accounts 返回全部账户标识，升序。
func (t *TimeStep) Accounts() []string {
	return nil
}

// Snapshot 导出校验状态。
func (t *TimeStep) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore 用导出内容重建校验状态。
func (t *TimeStep) Restore(data []byte) error {
	return errNotImplemented
}
