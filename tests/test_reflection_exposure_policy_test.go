package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-18"
)

func cartService() impl.ServiceInfo {
	return impl.ServiceInfo{
		Name:    "shop.v1.Cart",
		Package: "shop.v1",
		Methods: []impl.MethodInfo{
			{Name: "Get", Input: "GetRequest", Output: "Cart"},
			{Name: "Raw", Internal: true, Input: "RawRequest", Output: "Bytes"},
			{Name: "Drop", Input: "DropRequest", Output: "Empty"},
		},
		Descriptor: []byte("cart"),
	}
}

func TestRegisterRejectsEmptyName(t *testing.T) {
	impl.Reset()
	if err := impl.Register(impl.ServiceInfo{}); !errors.Is(err, impl.ErrEmptyName) {
		t.Fatalf("want ErrEmptyName, got %v", err)
	}
	if err := impl.Register(impl.ServiceInfo{Name: "   "}); !errors.Is(err, impl.ErrEmptyName) {
		t.Fatalf("want ErrEmptyName for blank name, got %v", err)
	}
}

func TestRegisterRejectsDuplicate(t *testing.T) {
	impl.Reset()
	si := cartService()
	if err := impl.Register(si); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := impl.Register(si); !errors.Is(err, impl.ErrDuplicateService) {
		t.Fatalf("want ErrDuplicateService, got %v", err)
	}
	if impl.Len() != 1 {
		t.Fatalf("want one service, got %d", impl.Len())
	}
}

func TestRegisterRejectsOverServiceLimit(t *testing.T) {
	impl.Reset()
	if err := impl.Configure(impl.WithMaxServices(1)); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if err := impl.Register(cartService()); err != nil {
		t.Fatalf("first register: %v", err)
	}
	second := impl.ServiceInfo{Name: "shop.v1.Order", Package: "shop.v1"}
	if err := impl.Register(second); !errors.Is(err, impl.ErrServiceLimit) {
		t.Fatalf("want ErrServiceLimit, got %v", err)
	}
	if impl.Len() != 1 {
		t.Fatalf("rejected service must not be stored, got %d", impl.Len())
	}
}

func TestRegisterRejectsOversizedDescriptor(t *testing.T) {
	impl.Reset()
	si := cartService()
	si.Descriptor = make([]byte, impl.DefaultMaxDescriptorBytes+1)
	if err := impl.Register(si); !errors.Is(err, impl.ErrDescriptorTooLarge) {
		t.Fatalf("want ErrDescriptorTooLarge, got %v", err)
	}
}

func TestRegisterRejectsTooManyMethods(t *testing.T) {
	impl.Reset()
	si := cartService()
	si.Methods = make([]impl.MethodInfo, impl.DefaultMaxMethods+1)
	for i := range si.Methods {
		si.Methods[i] = impl.MethodInfo{Name: "M" + strings.Repeat("x", i%3)}
	}
	if err := impl.Register(si); !errors.Is(err, impl.ErrTooManyMethods) {
		t.Fatalf("want ErrTooManyMethods, got %v", err)
	}
}

func TestSetPolicyRejectsStaleVersion(t *testing.T) {
	impl.Reset()
	if err := impl.Register(cartService()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := impl.SetPolicy("shop.v1.Cart", impl.Policy{Expose: true, Version: 3}); err != nil {
		t.Fatalf("set v3: %v", err)
	}
	if err := impl.SetPolicy("shop.v1.Cart", impl.Policy{Expose: true, Version: 3}); !errors.Is(err, impl.ErrStalePolicy) {
		t.Fatalf("want ErrStalePolicy for equal version, got %v", err)
	}
	if err := impl.SetPolicy("shop.v1.Cart", impl.Policy{Expose: true, Version: 2}); !errors.Is(err, impl.ErrStalePolicy) {
		t.Fatalf("want ErrStalePolicy for older version, got %v", err)
	}
	if err := impl.SetPolicy("shop.v1.Cart", impl.Policy{Expose: true, Version: 4}); err != nil {
		t.Fatalf("set v4: %v", err)
	}
}

func TestSetPolicyRejectsUnknownService(t *testing.T) {
	impl.Reset()
	if err := impl.SetPolicy("shop.v1.Ghost", impl.Policy{Expose: true, Version: 1}); !errors.Is(err, impl.ErrUnknownService) {
		t.Fatalf("want ErrUnknownService, got %v", err)
	}
}

func TestFilterHidesInternalAndNamedMethods(t *testing.T) {
	impl.Reset()
	si := cartService()
	pol := impl.Policy{Expose: true, HiddenMethods: []string{"Drop"}, Version: 1}
	out, err := impl.Filter(si, pol)
	if err != nil {
		t.Fatalf("filter: %v", err)
	}
	if len(out.Methods) != 1 || out.Methods[0].Name != "Get" {
		t.Fatalf("want only Get, got %+v", out.Methods)
	}
}

func TestFilterDoesNotMutateInput(t *testing.T) {
	impl.Reset()
	si := cartService()
	pol := impl.Policy{Expose: true, HiddenMethods: []string{"Drop"}, Version: 1}
	if _, err := impl.Filter(si, pol); err != nil {
		t.Fatalf("filter: %v", err)
	}
	again, err := impl.Filter(si, impl.Policy{Expose: true})
	if err != nil {
		t.Fatalf("second filter: %v", err)
	}
	if len(again.Methods) != 2 {
		t.Fatalf("want internal method only removed, got %+v", again.Methods)
	}
	if len(si.Methods) != 3 {
		t.Fatalf("filter must not change the input service, got %d methods", len(si.Methods))
	}
}

func TestFilterHidesWhenNotExposed(t *testing.T) {
	impl.Reset()
	out, err := impl.Filter(cartService(), impl.Policy{Expose: false, Version: 1})
	if err != nil {
		t.Fatalf("filter: %v", err)
	}
	if !out.Internal || len(out.Methods) != 0 {
		t.Fatalf("want hidden service without methods, got %+v", out)
	}
}

func TestListSortedAndFiltered(t *testing.T) {
	impl.Reset()
	if err := impl.Register(impl.ServiceInfo{Name: "shop.v1.Order", Package: "shop.v1"}); err != nil {
		t.Fatalf("register order: %v", err)
	}
	if err := impl.Register(cartService()); err != nil {
		t.Fatalf("register cart: %v", err)
	}
	if err := impl.Register(impl.ServiceInfo{Name: "shop.v1.Account", Package: "shop.v1"}); err != nil {
		t.Fatalf("register account: %v", err)
	}
	if err := impl.SetPolicy("shop.v1.Order", impl.Policy{Expose: false, Version: 1}); err != nil {
		t.Fatalf("hide order: %v", err)
	}
	got, err := impl.List("shop.v1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 2 || got[0].Name != "shop.v1.Account" || got[1].Name != "shop.v1.Cart" {
		t.Fatalf("want Account then Cart, got %+v", got)
	}
	if other, err := impl.List("pay.v1"); err != nil || len(other) != 0 {
		t.Fatalf("want empty list for other package, got %+v err=%v", other, err)
	}
}

func TestResolveHiddenServiceReturnsFalse(t *testing.T) {
	impl.Reset()
	if err := impl.Register(cartService()); err != nil {
		t.Fatalf("register cart: %v", err)
	}
	if err := impl.SetPolicy("shop.v1.Cart", impl.Policy{Expose: true, HiddenMethods: []string{"Drop"}, Version: 1}); err != nil {
		t.Fatalf("policy cart: %v", err)
	}
	if err := impl.Register(impl.ServiceInfo{Name: "shop.v1.Secret", Package: "shop.v1", Methods: []impl.MethodInfo{{Name: "Bury"}}}); err != nil {
		t.Fatalf("register secret: %v", err)
	}
	if err := impl.SetPolicy("shop.v1.Secret", impl.Policy{Expose: false, Version: 1}); err != nil {
		t.Fatalf("policy secret: %v", err)
	}
	if _, ok := impl.Resolve("shop.v1.Cart"); !ok {
		t.Fatalf("visible service must resolve")
	}
	if _, ok := impl.Resolve("shop.v1.Cart.Drop"); ok {
		t.Fatalf("hidden method must not resolve")
	}
	if _, ok := impl.Resolve("shop.v1.Secret"); ok {
		t.Fatalf("hidden service must not resolve")
	}
	if _, ok := impl.Resolve("shop.v1.Secret.Bury"); ok {
		t.Fatalf("method of hidden service must not resolve")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	impl.Reset()
	if err := impl.Register(cartService()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := impl.SetPolicy("shop.v1.Cart", impl.Policy{Expose: true, HiddenMethods: []string{"Drop"}, Version: 2}); err != nil {
		t.Fatalf("policy: %v", err)
	}
	state, err := impl.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(state.Services) != 1 || state.Services[0].Name != "shop.v1.Cart" {
		t.Fatalf("want one snapshot service, got %+v", state.Services)
	}
	impl.Reset()
	if err := impl.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if impl.Len() != 1 {
		t.Fatalf("want one restored service, got %d", impl.Len())
	}
	pol, err := impl.PolicyFor("shop.v1.Cart")
	if err != nil {
		t.Fatalf("policy after restore: %v", err)
	}
	if pol.Version != 2 || len(pol.HiddenMethods) != 1 || pol.HiddenMethods[0] != "Drop" {
		t.Fatalf("want restored policy v2 hiding Drop, got %+v", pol)
	}
	dup := impl.PolicyState{Services: []impl.ServiceInfo{
		{Name: "shop.v1.Cart"},
		{Name: "shop.v1.Cart"},
	}}
	if err := impl.Restore(dup); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("want ErrBadState for duplicate services, got %v", err)
	}
}

func TestExplainFormat(t *testing.T) {
	impl.Reset()
	got, err := impl.Explain(cartService())
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	want := "service=shop.v1.Cart package=shop.v1 methods=3 internal=false"
	if got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func TestConcurrentFilterSeesOnePolicyVersion(t *testing.T) {
	impl.Reset()
	if err := impl.Register(cartService()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := impl.SetPolicy("shop.v1.Cart", impl.Policy{Expose: true, HiddenMethods: []string{"Get"}, Version: 1}); err != nil {
		t.Fatalf("seed policy: %v", err)
	}
	si := impl.ServiceInfo{
		Name:    "shop.v1.Cart",
		Package: "shop.v1",
		Methods: []impl.MethodInfo{{Name: "Get"}, {Name: "Drop"}},
	}
	var writer sync.WaitGroup
	errs := make(chan string, 16)
	writer.Add(1)
	go func() {
		defer writer.Done()
		for v := 2; v <= 200; v++ {
			hidden := "Drop"
			if v%2 == 0 {
				hidden = "Get"
			}
			if err := impl.SetPolicy("shop.v1.Cart", impl.Policy{Expose: true, HiddenMethods: []string{hidden}, Version: v}); err != nil {
				errs <- "writer rejected version: " + err.Error()
				return
			}
		}
	}()
	var readers sync.WaitGroup
	for r := 0; r < 8; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for i := 0; i < 50; i++ {
				pol, err := impl.PolicyFor("shop.v1.Cart")
				if err != nil {
					errs <- "policy lookup failed: " + err.Error()
					return
				}
				out, err := impl.Filter(si, pol)
				if err != nil {
					errs <- "filter failed: " + err.Error()
					return
				}
				if len(out.Methods) != 1 {
					errs <- fmt.Sprintf("torn policy: %d methods visible", len(out.Methods))
					return
				}
			}
		}()
	}
	readers.Wait()
	writer.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}
