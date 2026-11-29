// Package task keeps a reflection exposure policy for gRPC services and trims
// service descriptors before they leave the process.
package task

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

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

// registry is one immutable generation of the whole policy state. Readers
// obtain a pointer to it once per call, so a call can never observe a state
// that is half-way through a policy update.
type registry struct {
	services  []ServiceInfo
	policies  map[string]Policy
	version   int
	maxSvcs   int
	maxMethod int
	maxDesc   int
}

var (
	regMu sync.Mutex
	reg   atomic.Pointer[registry]
)

func init() {
	reg.Store(newRegistry(DefaultMaxServices))
}

func newRegistry(maxSvcs int) *registry {
	return &registry{
		services:  make([]ServiceInfo, 0),
		policies:  make(map[string]Policy),
		maxSvcs:   maxSvcs,
		maxMethod: DefaultMaxMethods,
		maxDesc:   DefaultMaxDescriptorBytes,
	}
}

func current() *registry {
	r := reg.Load()
	if r == nil {
		return newRegistry(DefaultMaxServices)
	}
	return r
}

func cloneService(si ServiceInfo) ServiceInfo {
	cp := si
	if si.Methods != nil {
		cp.Methods = append([]MethodInfo(nil), si.Methods...)
	}
	if si.Descriptor != nil {
		cp.Descriptor = append([]byte(nil), si.Descriptor...)
	}
	return cp
}

func clonePolicy(pol Policy) Policy {
	cp := pol
	if pol.HiddenMethods != nil {
		cp.HiddenMethods = append([]string(nil), pol.HiddenMethods...)
	}
	return cp
}

// cloneForWrite produces an independent copy of a generation so that writers
// can mutate the copy and then publish it in one atomic swap.
func (r *registry) cloneForWrite() *registry {
	next := &registry{
		services:  make([]ServiceInfo, len(r.services), cap(r.services)),
		policies:  make(map[string]Policy, len(r.policies)),
		version:   r.version,
		maxSvcs:   r.maxSvcs,
		maxMethod: r.maxMethod,
		maxDesc:   r.maxDesc,
	}
	for i, si := range r.services {
		next.services[i] = cloneService(si)
	}
	for key, pol := range r.policies {
		next.policies[key] = clonePolicy(pol)
	}
	return next
}

func (r *registry) findService(name string) (ServiceInfo, bool) {
	for _, si := range r.services {
		if si.Name == name {
			return si, true
		}
	}
	return ServiceInfo{}, false
}

// knownPolicyKey reports whether key is a registered service or the package
// of a registered service.
func (r *registry) knownPolicyKey(key string) bool {
	for _, si := range r.services {
		if si.Name == key {
			return true
		}
		if si.Package != "" && si.Package == key {
			return true
		}
	}
	return false
}

// v1BasePackage maps an alpha package to its v1 counterpart. The empty string
// means the package does not participate in v1alpha inheritance.
func v1BasePackage(pkg string) string {
	if pkg == "" || !strings.HasSuffix(pkg, "v1alpha") {
		return ""
	}
	return pkg[:len(pkg)-len("v1alpha")] + "v1"
}

// policyForLocked resolves the effective policy of a registered service,
// including package fallback and v1alpha -> v1 inheritance.
func (r *registry) policyForLocked(si ServiceInfo) (Policy, error) {
	if pol, ok := r.policies[si.Name]; ok {
		return clonePolicy(pol), nil
	}
	if si.Package != "" {
		if pol, ok := r.policies[si.Package]; ok {
			return clonePolicy(pol), nil
		}
		if base := v1BasePackage(si.Package); base != "" {
			if pol, ok := r.policies[base]; ok {
				return clonePolicy(pol), nil
			}
		}
	}
	return Policy{}, ErrNoPolicy
}

// effectivePolicy behaves like policyForLocked but treats a missing policy as
// "exposed", which is the safe default used when rendering data.
func (r *registry) effectivePolicy(si ServiceInfo) Policy {
	if pol, err := r.policyForLocked(si); err == nil {
		return pol
	}
	return Policy{Expose: true}
}

// Register stores one service descriptor under its full service name.
func Register(si ServiceInfo) error {
	name := strings.TrimSpace(si.Name)
	if name == "" {
		return ErrEmptyName
	}

	regMu.Lock()
	defer regMu.Unlock()

	r := current()
	if _, ok := r.findService(name); ok {
		return ErrDuplicateService
	}
	if len(r.services) >= r.maxSvcs {
		return ErrServiceLimit
	}
	if len(si.Methods) > r.maxMethod {
		return ErrTooManyMethods
	}
	if len(si.Descriptor) > r.maxDesc {
		return ErrDescriptorTooLarge
	}

	stored := cloneService(si)
	stored.Name = name
	next := r.cloneForWrite()
	next.services = append(next.services, stored)
	reg.Store(next)
	return nil
}

// SetPolicy installs a newer exposure policy for a service or a package.
func SetPolicy(svc string, pol Policy) error {
	regMu.Lock()
	defer regMu.Unlock()

	r := current()
	if !r.knownPolicyKey(svc) {
		return ErrUnknownService
	}
	if existing, ok := r.policies[svc]; ok && pol.Version <= existing.Version {
		return ErrStalePolicy
	}

	next := r.cloneForWrite()
	next.policies[svc] = clonePolicy(pol)
	next.version++
	reg.Store(next)
	return nil
}

// PolicyFor resolves the effective policy of one service.
func PolicyFor(svc string) (Policy, error) {
	r := current()
	si, ok := r.findService(svc)
	if !ok {
		return Policy{}, ErrUnknownService
	}
	return r.policyForLocked(si)
}

// Filter returns a trimmed copy of a service under the given policy.
func Filter(si ServiceInfo, pol Policy) (ServiceInfo, error) {
	out := cloneService(si)
	if !pol.Expose {
		out.Internal = true
		out.Methods = []MethodInfo{}
		return out, nil
	}

	hidden := make(map[string]struct{}, len(pol.HiddenMethods))
	for _, name := range pol.HiddenMethods {
		hidden[name] = struct{}{}
	}

	methods := make([]MethodInfo, 0, len(out.Methods))
	for _, method := range out.Methods {
		if method.Internal {
			continue
		}
		if _, isHidden := hidden[method.Name]; isHidden {
			continue
		}
		methods = append(methods, method)
	}
	out.Methods = methods
	return out, nil
}

// List returns the visible services of one package in name order.
func List(pkg string) ([]ServiceInfo, error) {
	r := current()

	visible := make([]ServiceInfo, 0)
	for _, si := range r.services {
		if si.Package != pkg {
			continue
		}
		pol := r.effectivePolicy(si)
		if !pol.Expose {
			continue
		}
		filtered, err := Filter(si, pol)
		if err != nil {
			return nil, err
		}
		visible = append(visible, filtered)
	}

	sort.Slice(visible, func(i, j int) bool {
		return visible[i].Name < visible[j].Name
	})
	return visible, nil
}

// Resolve looks up a visible service or method by its full symbol.
func Resolve(sym string) (ServiceInfo, bool) {
	r := current()

	// Exact service-name matches win over prefix matches so that a service
	// whose name is a dotted prefix of another service cannot shadow it.
	for _, si := range r.services {
		if sym != si.Name {
			continue
		}
		pol := r.effectivePolicy(si)
		if !pol.Expose {
			continue
		}
		out, err := Filter(si, pol)
		if err != nil {
			return ServiceInfo{}, false
		}
		return out, true
	}

	// Only direct method symbols may resolve through a service symbol.
	// Nested dotted symbols (e.g. message types) stay unreachable.
	for _, si := range r.services {
		if !strings.HasPrefix(sym, si.Name+".") {
			continue
		}
		methodName := sym[len(si.Name)+1:]
		if strings.Contains(methodName, ".") {
			continue
		}

		pol := r.effectivePolicy(si)
		if !pol.Expose {
			return ServiceInfo{}, false
		}
		hidden := make(map[string]struct{}, len(pol.HiddenMethods))
		for _, name := range pol.HiddenMethods {
			hidden[name] = struct{}{}
		}
		for _, method := range si.Methods {
			if method.Name != methodName || method.Internal {
				continue
			}
			if _, isHidden := hidden[method.Name]; isHidden {
				return ServiceInfo{}, false
			}
			out, err := Filter(si, pol)
			if err != nil {
				return ServiceInfo{}, false
			}
			return out, true
		}
		return ServiceInfo{}, false
	}
	return ServiceInfo{}, false
}

// Explain renders the exposure summary of one service.
func Explain(si ServiceInfo) (string, error) {
	internal := "false"
	if si.Internal {
		internal = "true"
	}
	return "service=" + si.Name +
		" package=" + si.Package +
		" methods=" + strconv.Itoa(len(si.Methods)) +
		" internal=" + internal, nil
}

// Snapshot serialises services, policies and the policy version.
func Snapshot() (PolicyState, error) {
	r := current()

	services := make([]ServiceInfo, len(r.services))
	for i, si := range r.services {
		services[i] = cloneService(si)
	}
	policies := make(map[string]Policy, len(r.policies))
	for key, pol := range r.policies {
		policies[key] = clonePolicy(pol)
	}
	return PolicyState{
		Services: services,
		Policies: policies,
		Version:  r.version,
	}, nil
}

// Restore replaces the whole registry with a snapshot, all or nothing.
func Restore(st PolicyState) error {
	if st.Version < 0 {
		return ErrBadState
	}

	seen := make(map[string]struct{}, len(st.Services))
	for _, si := range st.Services {
		name := strings.TrimSpace(si.Name)
		if name == "" {
			return ErrBadState
		}
		if _, dup := seen[name]; dup {
			return ErrBadState
		}
		seen[name] = struct{}{}
	}

	regMu.Lock()
	defer regMu.Unlock()

	r := current()
	next := newRegistry(r.maxSvcs)
	next.version = st.Version
	for _, si := range st.Services {
		stored := cloneService(si)
		stored.Name = strings.TrimSpace(stored.Name)
		next.services = append(next.services, stored)
	}
	for key, pol := range st.Policies {
		next.policies[key] = clonePolicy(pol)
	}
	reg.Store(next)
	return nil
}

// WithMaxServices sets the process-wide service limit.
func WithMaxServices(n int) Option {
	return func(o *options) {
		o.maxServices = n
	}
}

// Configure applies defaults and clears the registry.
func Configure(opts ...Option) error {
	o := &options{maxServices: DefaultMaxServices}
	for _, opt := range opts {
		if opt != nil {
			opt(o)
		}
	}

	regMu.Lock()
	defer regMu.Unlock()

	reg.Store(newRegistry(o.maxServices))
	return nil
}

// Reset clears the registry and restores the default limits.
func Reset() {
	regMu.Lock()
	defer regMu.Unlock()
	reg.Store(newRegistry(DefaultMaxServices))
}

// Len reports how many services are registered.
func Len() int {
	return len(current().services)
}
