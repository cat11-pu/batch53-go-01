// Package task keeps a reflection exposure policy for gRPC services and trims
// service descriptors before they leave the process.
package task

import "errors"

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

// Errors returned by the exposure policy module.
var (
	ErrEmptyName          = errors.New("service name is empty")
	ErrDuplicateService   = errors.New("service is already registered")
	ErrServiceLimit       = errors.New("service limit reached")
	ErrDescriptorTooLarge = errors.New("descriptor exceeds byte limit")
	ErrTooManyMethods     = errors.New("method limit reached")
	ErrUnknownService     = errors.New("service is not registered")
	ErrStalePolicy        = errors.New("policy version is stale")
	ErrNoPolicy           = errors.New("no policy for service")
	ErrBadState           = errors.New("policy state is invalid")
)

// Defaults and caps used by the exposure policy module.
const (
	// DefaultMaxServices caps how many services may be registered.
	DefaultMaxServices = 32
	// DefaultMaxMethods caps how many methods one service may carry.
	DefaultMaxMethods = 64
	// DefaultMaxDescriptorBytes caps the descriptor size of one service.
	DefaultMaxDescriptorBytes = 1024
)

// MethodInfo is one RPC method of a service.
type MethodInfo struct {
	Name     string
	Internal bool
	Input    string
	Output   string
}

// ServiceInfo is one registered gRPC service and its descriptor.
type ServiceInfo struct {
	Name       string
	Package    string
	Internal   bool
	Methods    []MethodInfo
	Descriptor []byte
}

// Policy is the exposure decision for one service or one package.
type Policy struct {
	Expose        bool
	HiddenMethods []string
	Version       int
}

// PolicyState is the full replaceable state of the registry.
type PolicyState struct {
	Services []ServiceInfo
	Policies map[string]Policy
	Version  int
}

// Option configures process-wide defaults.
type Option func(*options)

// options carries the process-wide defaults.
type options struct {
	maxServices int
}

// Register stores one service descriptor under its full service name.
func Register(si ServiceInfo) error { return errNotImplemented }

// SetPolicy installs a newer exposure policy for a service or a package.
func SetPolicy(svc string, pol Policy) error { return errNotImplemented }

// PolicyFor resolves the effective policy of one service.
func PolicyFor(svc string) (Policy, error) { return Policy{}, errNotImplemented }

// Filter returns a trimmed copy of a service under the given policy.
func Filter(si ServiceInfo, pol Policy) (ServiceInfo, error) { return ServiceInfo{}, errNotImplemented }

// List returns the visible services of one package in name order.
func List(pkg string) ([]ServiceInfo, error) { return nil, errNotImplemented }

// Resolve looks up a visible service or method by its full symbol.
func Resolve(sym string) (ServiceInfo, bool) { return ServiceInfo{}, false }

// Explain renders the exposure summary of one service.
func Explain(si ServiceInfo) (string, error) { return "", errNotImplemented }

// Snapshot serialises services, policies and the policy version.
func Snapshot() (PolicyState, error) { return PolicyState{}, errNotImplemented }

// Restore replaces the whole registry with a snapshot, all or nothing.
func Restore(st PolicyState) error { return errNotImplemented }

// WithMaxServices sets the process-wide service limit.
func WithMaxServices(n int) Option { return func(o *options) {} }

// Configure applies defaults and clears the registry.
func Configure(opts ...Option) error { return errNotImplemented }

// Reset clears the registry and restores the default limits.
func Reset() {}

// Len reports how many services are registered.
func Len() int { return 0 }
