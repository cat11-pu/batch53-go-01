package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrAccountUnknown  = errors.New("account unknown")
	ErrAlreadyEnrolled = errors.New("account already enrolled")
	ErrCodeMismatch    = errors.New("code mismatch")
	ErrCodeReplay      = errors.New("code step already used")
	ErrInvalidDrift    = errors.New("invalid drift")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

const (
	defaultPeriod = 30 * time.Second
	defaultDigits = 6
	secretSize    = 20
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
	mu       sync.Mutex
	cfg      GuardConfig
	accounts map[string]*accountState
}

type accountState struct {
	id        string
	epoch     int
	secret    []byte
	createdAt time.Time
	drift     int

	used map[int64]struct{}

	// maxAccepted is a per-generation monotonic watermark. It is kept even
	// when old entries leave used, so pruning cannot make a replay valid.
	maxAccepted       int64
	hasMaxAccepted    bool
	lastAcceptedBase  int64
	hasAcceptedAtBase bool
}

// NewTimeStep 建立校验状态。
func NewTimeStep(cfg GuardConfig) *TimeStep {
	cfg = normalizeConfig(cfg)
	return &TimeStep{state: &guardState{
		cfg:      cfg,
		accounts: make(map[string]*accountState),
	}}
}

// Enroll 为一个账户生成密钥并建立代际。
func (t *TimeStep) Enroll(accountID string, now time.Time) (Generation, error) {
	if accountID == "" {
		return Generation{}, ErrInvalidInput
	}

	secret := make([]byte, secretSize)
	if _, err := rand.Read(secret); err != nil {
		return Generation{}, err
	}

	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	if _, ok := t.state.accounts[accountID]; ok {
		return Generation{}, ErrAlreadyEnrolled
	}

	account := &accountState{
		id:        accountID,
		epoch:     1,
		secret:    secret,
		createdAt: now,
		drift:     t.state.cfg.MaxDrift,
		used:      make(map[int64]struct{}),
	}
	t.state.accounts[accountID] = account

	return Generation{
		AccountID: accountID,
		Epoch:     account.epoch,
		Secret:    cloneBytes(secret),
		CreatedAt: now,
	}, nil
}

// Verify 校验一次动态口令。
func (t *TimeStep) Verify(accountID, code string, now time.Time) (Verdict, error) {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	account, ok := t.state.accounts[accountID]
	if !ok {
		return Verdict{}, ErrAccountUnknown
	}
	if code == "" {
		return Verdict{}, ErrCodeMismatch
	}

	current := t.stepAt(now)
	hit, found := account.matchingStep(code, current, t.state.cfg.Digits)
	if !found {
		return Verdict{}, ErrCodeMismatch
	}

	if _, replayed := account.used[hit]; replayed {
		return Verdict{}, ErrCodeReplay
	}

	// Accepting a step is monotonic. The base-step watermark additionally
	// prevents an adjacent code from being consumed in the same period while
	// still allowing normal forward drift on a fresh request.
	if account.hasMaxAccepted && current < account.maxAccepted {
		return Verdict{}, ErrCodeReplay
	}
	if account.hasMaxAccepted && hit <= account.maxAccepted {
		return Verdict{}, ErrCodeReplay
	}
	if account.hasAcceptedAtBase && current <= account.lastAcceptedBase {
		return Verdict{}, ErrCodeReplay
	}

	account.used[hit] = struct{}{}
	account.maxAccepted = hit
	account.hasMaxAccepted = true
	account.lastAcceptedBase = current
	account.hasAcceptedAtBase = true

	return Verdict{
		Valid:      true,
		Step:       hit,
		Drift:      int(hit - current),
		Generation: account.epoch,
	}, nil
}

func (a *accountState) matchingStep(code string, current int64, digits int) (int64, bool) {
	var best int64
	found := false

	consider := func(step int64, distance int) {
		if hmac.Equal([]byte(code), []byte(totpCode(a.secret, step, digits))) {
			if !found ||
				distance < absDistance(best-current) ||
				(distance == absDistance(best-current) && step < best) {
				best = step
				found = true
			}
		}
	}

	// Visiting the current step first and then the lower/upper pair keeps
	// ties deterministic: the smaller step wins at equal absolute drift.
	consider(current, 0)
	for distance := 1; distance <= a.drift; distance++ {
		consider(current-int64(distance), distance)
		consider(current+int64(distance), distance)
	}
	return best, found
}

// UsedSteps 返回某账户在当前代际下已用的步号，升序。
func (t *TimeStep) UsedSteps(accountID string) []int64 {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	account, ok := t.state.accounts[accountID]
	if !ok {
		return nil
	}

	steps := make([]int64, 0, len(account.used))
	for step := range account.used {
		steps = append(steps, step)
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i] < steps[j] })
	return steps
}

// RotateSecret 轮换账户密钥并进入新一代际。
func (t *TimeStep) RotateSecret(accountID string) (Generation, error) {
	secret := make([]byte, secretSize)
	if _, err := rand.Read(secret); err != nil {
		return Generation{}, err
	}

	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	account, ok := t.state.accounts[accountID]
	if !ok {
		return Generation{}, ErrAccountUnknown
	}

	now := time.Now()
	account.epoch++
	account.secret = secret
	account.createdAt = now
	account.used = make(map[int64]struct{})
	account.maxAccepted = 0
	account.hasMaxAccepted = false
	account.lastAcceptedBase = 0
	account.hasAcceptedAtBase = false

	return Generation{
		AccountID: account.id,
		Epoch:     account.epoch,
		Secret:    cloneBytes(secret),
		CreatedAt: now,
	}, nil
}

// SetDrift 设置账户允许的漂移步数。
func (t *TimeStep) SetDrift(accountID string, steps int) error {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	account, ok := t.state.accounts[accountID]
	if !ok {
		return ErrAccountUnknown
	}
	if steps < 0 || steps > t.state.cfg.MaxDrift {
		return ErrInvalidDrift
	}
	account.drift = steps
	return nil
}

// Drift 返回账户当前漂移步数。
func (t *TimeStep) Drift(accountID string) (int, bool) {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	account, ok := t.state.accounts[accountID]
	if !ok {
		return 0, false
	}
	return account.drift, true
}

// Prune 清理超出保留窗口的已用步并返回清理条数。
func (t *TimeStep) Prune(now time.Time) int {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	current := t.stepAt(now)
	removed := 0
	for _, account := range t.state.accounts {
		// Do not drop a step that is still reachable by this account's current
		// drift window, even if WindowSteps is configured smaller than drift.
		retention := t.state.cfg.WindowSteps
		if account.drift > retention {
			retention = account.drift
		}
		cutoff := current - int64(retention)
		for step := range account.used {
			if step < cutoff {
				delete(account.used, step)
				removed++
			}
		}
	}
	return removed
}

// Accounts 返回全部账户标识，升序。
func (t *TimeStep) Accounts() []string {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	accounts := make([]string, 0, len(t.state.accounts))
	for accountID := range t.state.accounts {
		accounts = append(accounts, accountID)
	}
	sort.Strings(accounts)
	return accounts
}

type snapshotData struct {
	Version  int               `json:"version"`
	Config   snapshotConfig    `json:"config"`
	Accounts []snapshotAccount `json:"accounts"`
}

type snapshotConfig struct {
	PeriodNanos int64 `json:"period_nanos"`
	Digits      int   `json:"digits"`
	MaxDrift    int   `json:"max_drift"`
	WindowSteps int   `json:"window_steps"`
}

type snapshotAccount struct {
	AccountID string    `json:"account_id"`
	Epoch     int       `json:"epoch"`
	Secret    []byte    `json:"secret"`
	CreatedAt time.Time `json:"created_at"`
	Drift     int       `json:"drift"`
	UsedSteps []int64   `json:"used_steps"`

	MaxAccepted       int64 `json:"max_accepted"`
	HasMaxAccepted    bool  `json:"has_max_accepted"`
	LastAcceptedBase  int64 `json:"last_accepted_base"`
	HasAcceptedAtBase bool  `json:"has_accepted_at_base"`
}

const snapshotVersion = 1

// Snapshot 导出校验状态。
func (t *TimeStep) Snapshot() ([]byte, error) {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	snap := snapshotData{
		Version: snapshotVersion,
		Config: snapshotConfig{
			PeriodNanos: int64(t.state.cfg.Period),
			Digits:      t.state.cfg.Digits,
			MaxDrift:    t.state.cfg.MaxDrift,
			WindowSteps: t.state.cfg.WindowSteps,
		},
		Accounts: make([]snapshotAccount, 0, len(t.state.accounts)),
	}

	for _, account := range t.state.accounts {
		used := make([]int64, 0, len(account.used))
		for step := range account.used {
			used = append(used, step)
		}
		sort.Slice(used, func(i, j int) bool { return used[i] < used[j] })

		snap.Accounts = append(snap.Accounts, snapshotAccount{
			AccountID:         account.id,
			Epoch:             account.epoch,
			Secret:            cloneBytes(account.secret),
			CreatedAt:         account.createdAt,
			Drift:             account.drift,
			UsedSteps:         used,
			MaxAccepted:       account.maxAccepted,
			HasMaxAccepted:    account.hasMaxAccepted,
			LastAcceptedBase:  account.lastAcceptedBase,
			HasAcceptedAtBase: account.hasAcceptedAtBase,
		})
	}
	sort.Slice(snap.Accounts, func(i, j int) bool {
		return snap.Accounts[i].AccountID < snap.Accounts[j].AccountID
	})

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	return data, nil
}

// Restore 用导出内容重建校验状态。
func (t *TimeStep) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var snap snapshotData
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshot(snap); err != nil {
		return err
	}

	accounts := make(map[string]*accountState, len(snap.Accounts))
	for _, saved := range snap.Accounts {
		used := make(map[int64]struct{}, len(saved.UsedSteps))
		for _, step := range saved.UsedSteps {
			used[step] = struct{}{}
		}
		accounts[saved.AccountID] = &accountState{
			id:                saved.AccountID,
			epoch:             saved.Epoch,
			secret:            cloneBytes(saved.Secret),
			createdAt:         saved.CreatedAt,
			drift:             saved.Drift,
			used:              used,
			maxAccepted:       saved.MaxAccepted,
			hasMaxAccepted:    saved.HasMaxAccepted,
			lastAcceptedBase:  saved.LastAcceptedBase,
			hasAcceptedAtBase: saved.HasAcceptedAtBase,
		}
	}

	cfg := GuardConfig{
		Period:      time.Duration(snap.Config.PeriodNanos),
		Digits:      snap.Config.Digits,
		MaxDrift:    snap.Config.MaxDrift,
		WindowSteps: snap.Config.WindowSteps,
	}

	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	t.state.cfg = cfg
	t.state.accounts = accounts
	return nil
}

func validateSnapshot(snap snapshotData) error {
	if snap.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if snap.Config.PeriodNanos <= 0 ||
		snap.Config.Digits <= 0 ||
		snap.Config.MaxDrift < 0 ||
		snap.Config.WindowSteps < 0 {
		return ErrInvalidSnapshot
	}

	seen := make(map[string]struct{}, len(snap.Accounts))
	for _, account := range snap.Accounts {
		if account.AccountID == "" || account.Epoch < 1 || len(account.Secret) != secretSize {
			return ErrInvalidSnapshot
		}
		if _, ok := seen[account.AccountID]; ok {
			return ErrInvalidSnapshot
		}
		seen[account.AccountID] = struct{}{}

		if account.Drift < 0 || account.Drift > snap.Config.MaxDrift {
			return ErrInvalidSnapshot
		}

		usedSeen := make(map[int64]struct{}, len(account.UsedSteps))
		for _, step := range account.UsedSteps {
			if _, ok := usedSeen[step]; ok {
				return ErrInvalidSnapshot
			}
			usedSeen[step] = struct{}{}
		}
	}
	return nil
}

func normalizeConfig(cfg GuardConfig) GuardConfig {
	if cfg.Period <= 0 {
		cfg.Period = defaultPeriod
	}
	if cfg.Digits <= 0 {
		cfg.Digits = defaultDigits
	}
	if cfg.MaxDrift < 0 {
		cfg.MaxDrift = 0
	}
	if cfg.WindowSteps < 0 {
		cfg.WindowSteps = 0
	}
	return cfg
}

func (t *TimeStep) stepAt(now time.Time) int64 {
	period := int64(t.state.cfg.Period)
	if period <= 0 {
		period = int64(defaultPeriod)
	}
	return now.UnixNano() / period
}

func totpCode(secret []byte, step int64, digits int) string {
	if digits <= 0 {
		digits = defaultDigits
	}

	var message [8]byte
	binary.BigEndian.PutUint64(message[:], uint64(step))

	mac := hmac.New(sha1.New, secret)
	_, _ = mac.Write(message[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint64(sum[offset])&0x7f)<<24 |
		uint64(sum[offset+1])<<16 |
		uint64(sum[offset+2])<<8 |
		uint64(sum[offset+3])

	if digits < 19 {
		modulus := uint64(1)
		for i := 0; i < digits; i++ {
			modulus *= 10
		}
		value %= modulus
	}

	code := strconv.FormatUint(value, 10)
	if len(code) < digits {
		code = strings.Repeat("0", digits-len(code)) + code
	}
	return code
}

func absDistance(value int64) int {
	if value < 0 {
		value = -value
	}
	return int(value)
}

func cloneBytes(data []byte) []byte {
	if data == nil {
		return nil
	}
	cloned := make([]byte, len(data))
	copy(cloned, data)
	return cloned
}
