package tenancy

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

// helpers

const (
	nameKey = "name"
	pipeAB  = "a|b" // the federated selector of tenants a and b
)

func grafanaOrg(name string, admins, editors, viewers []string, tenantNames []string) *unstructured.Unstructured {
	tenants := make([]Tenant, len(tenantNames))
	for i, n := range tenantNames {
		tenants[i] = Tenant{Name: n}
	}
	return grafanaOrgTyped(name, admins, editors, viewers, tenants)
}

// grafanaOrgTyped is grafanaOrg with the tenants' types; a tenant without
// types is written without the field.
func grafanaOrgTyped(name string, admins, editors, viewers []string, typed []Tenant) *unstructured.Unstructured {
	toIface := func(ss []string) []interface{} {
		out := make([]interface{}, len(ss))
		for i, s := range ss {
			out[i] = s
		}
		return out
	}
	tenants := make([]interface{}, len(typed))
	for i, t := range typed {
		tenant := map[string]interface{}{nameKey: t.Name}
		if len(t.Types) > 0 {
			tenant["types"] = toIface(t.Types)
		}
		tenants[i] = tenant
	}
	rbac := map[string]interface{}{}
	if len(admins) > 0 {
		rbac["admins"] = toIface(admins)
	}
	if len(editors) > 0 {
		rbac["editors"] = toIface(editors)
	}
	if len(viewers) > 0 {
		rbac["viewers"] = toIface(viewers)
	}
	return &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "observability.giantswarm.io/v1alpha2",
			"kind":       "GrafanaOrganization",
			"metadata":   map[string]interface{}{nameKey: name},
			"spec": map[string]interface{}{
				"rbac":    rbac,
				"tenants": tenants,
			},
		},
	}
}

func newTestResolver(objs ...runtime.Object) *Resolver {
	fakeClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), objs...)
	return NewResolver(fakeClient)
}

// --- SelectOrgID ---

func TestSelectOrgIDNoTenants(t *testing.T) {
	_, err := SelectOrgID(nil, "")
	if err == nil {
		t.Error("expected error for empty tenant list")
	}
}

func TestSelectOrgIDSingleTenantNoOverride(t *testing.T) {
	got, err := SelectOrgID([]string{tenantProdEU}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got != tenantProdEU {
		t.Errorf("expected %q, got %q", tenantProdEU, got)
	}
}

func TestSelectOrgIDMultiTenantNoOverride(t *testing.T) {
	// Multiple tenants should be joined with "|" for Mimir fan-out.
	got, err := SelectOrgID([]string{"a", "b"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got != pipeAB {
		t.Errorf("expected %q, got %q", pipeAB, got)
	}
}

func TestSelectOrgIDValidOverride(t *testing.T) {
	got, err := SelectOrgID([]string{"a", "b", "c"}, "b")
	if err != nil {
		t.Fatal(err)
	}
	if got != "b" {
		t.Errorf("expected %q, got %q", "b", got)
	}
}

func TestSelectOrgIDInvalidOverride(t *testing.T) {
	_, err := SelectOrgID([]string{"a", "b"}, "z")
	if err == nil {
		t.Error("expected error for org_id not in allowed list")
	}
}

func TestSelectOrgIDPipeSeparatedValid(t *testing.T) {
	// Pipe-separated override where all parts are in allowed list.
	got, err := SelectOrgID([]string{"a", "b", "c"}, pipeAB)
	if err != nil {
		t.Fatal(err)
	}
	if got != pipeAB {
		t.Errorf("expected %q, got %q", pipeAB, got)
	}
}

func TestSelectOrgIDPipeSeparatedInvalid(t *testing.T) {
	// One part not in allowed list should fail.
	_, err := SelectOrgID([]string{"a", "b"}, "a|z")
	if err == nil {
		t.Error("expected error when one pipe-separated part is not in allowed list")
	}
}

func TestSelectOrgIDNormalizesOverride(t *testing.T) {
	// A pipe-separated override is sent trimmed and deduplicated.
	got, err := SelectOrgID([]string{"a", "b", "c"}, " a | b |a")
	if err != nil {
		t.Fatal(err)
	}
	if got != pipeAB {
		t.Errorf("expected %q, got %q", pipeAB, got)
	}
}

// --- SelectOrgIDs ---

func TestSelectOrgIDsNoTenants(t *testing.T) {
	if _, err := SelectOrgIDs(nil, ""); err == nil {
		t.Error("expected error for empty tenant list")
	}
}

func TestSelectOrgIDsNoOverride(t *testing.T) {
	// Every tenant, one request each, in a copy of the list.
	tenants := []string{"a", "b"}
	got, err := SelectOrgIDs(tenants, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, tenants) {
		t.Errorf("expected %v, got %v", tenants, got)
	}
	got[0] = overwrittenMark
	if tenants[0] != "a" {
		t.Error("SelectOrgIDs returned the caller's slice, not a copy")
	}
}

func TestSelectOrgIDsOverride(t *testing.T) {
	tests := []struct {
		override string
		want     []string
	}{
		{"b", []string{"b"}},
		{pipeAB, []string{"a", "b"}},
		{" b | a ", []string{"b", "a"}},
		{"a|a", []string{"a"}},
	}
	for _, tt := range tests {
		got, err := SelectOrgIDs([]string{"a", "b", "c"}, tt.override)
		if err != nil {
			t.Fatalf("override %q: %v", tt.override, err)
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("override %q: expected %v, got %v", tt.override, tt.want, got)
		}
	}
}

func TestSelectOrgIDsInvalidOverride(t *testing.T) {
	// The error names the tenants the caller may address.
	_, err := SelectOrgIDs([]string{"a", "b"}, "a|z")
	if err == nil || !strings.Contains(err.Error(), `"z"`) || !strings.Contains(err.Error(), "(a, b)") {
		t.Errorf("expected an error naming the part and the tenants, got %v", err)
	}
}

// --- Tenant types ---

func TestTenantHasType(t *testing.T) {
	tests := []struct {
		types          []string
		data, alerting bool
	}{
		{nil, true, false}, // the CRD's default
		{[]string{TenantTypeData}, true, false},
		{[]string{TenantTypeAlerting}, false, true},
		{[]string{TenantTypeData, TenantTypeAlerting}, true, true},
	}
	for _, tt := range tests {
		tenant := Tenant{Name: tenantProdEU, Types: tt.types}
		if got := tenant.HasType(TenantTypeData); got != tt.data {
			t.Errorf("types %v: HasType(data) = %v, want %v", tt.types, got, tt.data)
		}
		if got := tenant.HasType(TenantTypeAlerting); got != tt.alerting {
			t.Errorf("types %v: HasType(alerting) = %v, want %v", tt.types, got, tt.alerting)
		}
	}
}

// An organisation with one alerting tenant: the Alertmanager reads it alone.
func TestAlertingTenantsForGroupsOne(t *testing.T) {
	org := grafanaOrgTyped("my-org", []string{groupTeamOps}, nil, nil, []Tenant{
		{Name: tenantProdEU, Types: []string{TenantTypeData, TenantTypeAlerting}},
	})
	r := newTestResolver(org)

	got, err := r.AlertingTenantsForGroups(context.Background(), []string{groupTeamOps})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{tenantProdEU}; !reflect.DeepEqual(got, want) {
		t.Errorf("expected %v, got %v", want, got)
	}
}

// Data-only tenants beside an alerting one: the querier federates all of
// them, the Alertmanager sees the alerting one only. One data-only tenant
// lists no types, the CRD's default.
func TestAlertingTenantsForGroupsDataOnlyExcluded(t *testing.T) {
	org := grafanaOrgTyped("my-org", []string{groupTeamOps}, nil, nil, []Tenant{
		{Name: tenantProdEU, Types: []string{TenantTypeData, TenantTypeAlerting}},
		{Name: tenantStaging},
		{Name: tenantProdUS, Types: []string{TenantTypeData}},
	})
	r := newTestResolver(org)

	all, err := r.TenantsForGroups(context.Background(), []string{groupTeamOps})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{tenantProdEU, tenantProdUS, tenantStaging}; !reflect.DeepEqual(all, want) {
		t.Errorf("TenantsForGroups: expected %v, got %v", want, all)
	}

	alerting, err := r.AlertingTenantsForGroups(context.Background(), []string{groupTeamOps})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{tenantProdEU}; !reflect.DeepEqual(alerting, want) {
		t.Errorf("AlertingTenantsForGroups: expected %v, got %v", want, alerting)
	}
}

// Several alerting tenants across organisations, one of them alerting in
// one organisation only: all of them, sorted and deduplicated.
func TestAlertingTenantsForGroupsSeveral(t *testing.T) {
	org1 := grafanaOrgTyped("org1", []string{groupTeamOps}, nil, nil, []Tenant{
		{Name: tenantProdUS, Types: []string{TenantTypeAlerting}},
		{Name: tenantStaging, Types: []string{TenantTypeData}},
	})
	org2 := grafanaOrgTyped("org2", nil, []string{groupTeamOps}, nil, []Tenant{
		{Name: tenantProdEU, Types: []string{TenantTypeData, TenantTypeAlerting}},
		{Name: tenantStaging, Types: []string{TenantTypeAlerting}},
	})
	r := newTestResolver(org1, org2)

	got, err := r.AlertingTenantsForGroups(context.Background(), []string{groupTeamOps})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{tenantProdEU, tenantProdUS, tenantStaging}; !reflect.DeepEqual(got, want) {
		t.Errorf("expected %v, got %v", want, got)
	}
}

func TestAlertingTenantsForGroupsNone(t *testing.T) {
	org := grafanaOrgTyped("my-org", []string{groupTeamOps}, nil, nil, []Tenant{{Name: tenantProdEU}})
	r := newTestResolver(org)

	got, err := r.AlertingTenantsForGroups(context.Background(), []string{groupTeamOps})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("expected no alerting tenant, got %v", got)
	}
}

// --- Resolver.TenantsForGroups ---

func TestTenantsForGroupsMatch(t *testing.T) {
	org := grafanaOrg("my-org", []string{groupTeamOps}, nil, nil, []string{tenantProdEU, tenantProdUS})
	r := newTestResolver(org)

	tenants, err := r.TenantsForGroups(context.Background(), []string{groupTeamOps})
	if err != nil {
		t.Fatal(err)
	}
	if len(tenants) != 2 {
		t.Fatalf("expected 2 tenants, got %v", tenants)
	}
	// Result is sorted
	if tenants[0] != tenantProdEU || tenants[1] != tenantProdUS {
		t.Errorf("unexpected tenants: %v", tenants)
	}
}

func TestTenantsForGroupsNoMatch(t *testing.T) {
	org := grafanaOrg("my-org", []string{groupTeamOps}, nil, nil, []string{tenantProdEU})
	r := newTestResolver(org)

	tenants, err := r.TenantsForGroups(context.Background(), []string{"other-team"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tenants) != 0 {
		t.Errorf("expected 0 tenants for non-matching group, got %v", tenants)
	}
}

func TestTenantsForGroupsEditorMatch(t *testing.T) {
	org := grafanaOrg("my-org", nil, []string{groupTeamDev}, nil, []string{tenantStaging})
	r := newTestResolver(org)

	tenants, err := r.TenantsForGroups(context.Background(), []string{groupTeamDev})
	if err != nil {
		t.Fatal(err)
	}
	if len(tenants) != 1 || tenants[0] != tenantStaging {
		t.Errorf("expected [staging], got %v", tenants)
	}
}

func TestTenantsForGroupsViewerMatch(t *testing.T) {
	org := grafanaOrg("my-org", nil, nil, []string{"team-viewer"}, []string{"prod"})
	r := newTestResolver(org)

	tenants, err := r.TenantsForGroups(context.Background(), []string{"team-viewer"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tenants) != 1 || tenants[0] != "prod" {
		t.Errorf("expected [prod], got %v", tenants)
	}
}

func TestTenantsForGroupsDeduplication(t *testing.T) {
	// Two orgs with overlapping tenants — result should be deduplicated.
	org1 := grafanaOrg("org1", []string{groupTeamOps}, nil, nil, []string{"shared", tenantProdEU})
	org2 := grafanaOrg("org2", []string{groupTeamOps}, nil, nil, []string{"shared", tenantProdUS})
	r := newTestResolver(org1, org2)

	tenants, err := r.TenantsForGroups(context.Background(), []string{groupTeamOps})
	if err != nil {
		t.Fatal(err)
	}
	if len(tenants) != 3 {
		t.Errorf("expected 3 deduplicated tenants, got %v", tenants)
	}
}

// listCounter makes the resolver's lists count, and fail while failing is set.
type listCounter struct {
	lists   atomic.Int32
	failing atomic.Bool
}

func (c *listCounter) resolver(objs ...runtime.Object) *Resolver {
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), objs...)
	client.PrependReactor("list", grafanaOrgResource, func(k8stesting.Action) (bool, runtime.Object, error) {
		c.lists.Add(1)
		if c.failing.Load() {
			return true, nil, errors.New("api server unavailable")
		}
		return false, nil, nil
	})
	return NewResolver(client)
}

// Callers in different groups share one list per cacheTTL.
func TestTenantsForGroupsListsOncePerTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var counter listCounter
		r := counter.resolver(
			grafanaOrg("ops", []string{groupTeamOps}, nil, nil, []string{tenantProdEU}),
			grafanaOrg("dev", []string{groupTeamDev}, nil, nil, []string{tenantStaging}),
		)

		for group, want := range map[string]string{groupTeamOps: tenantProdEU, groupTeamDev: tenantStaging} {
			tenants, err := r.TenantsForGroups(t.Context(), []string{group})
			require.NoError(t, err)
			require.Equal(t, []string{want}, tenants)
		}
		require.EqualValues(t, 1, counter.lists.Load())

		time.Sleep(cacheTTL)
		_, err := r.TenantsForGroups(t.Context(), []string{groupTeamOps})
		require.NoError(t, err)
		require.EqualValues(t, 2, counter.lists.Load())
	})
}

// While the Kubernetes API fails, the last list grants access up to
// maxStaleness and nothing after it, until a list succeeds again.
func TestTenantsForGroupsBoundsStaleness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var counter listCounter
		r := counter.resolver(grafanaOrg("ops", []string{groupTeamOps}, nil, nil, []string{tenantProdEU}))
		_, err := r.TenantsForGroups(t.Context(), []string{groupTeamOps})
		require.NoError(t, err)

		counter.failing.Store(true)
		time.Sleep(maxStaleness - time.Second)
		tenants, err := r.TenantsForGroups(t.Context(), []string{groupTeamOps})
		require.NoError(t, err)
		require.Equal(t, []string{tenantProdEU}, tenants)

		time.Sleep(time.Second)
		_, err = r.TenantsForGroups(t.Context(), []string{groupTeamOps})
		require.ErrorContains(t, err, "api server unavailable")

		counter.failing.Store(false)
		tenants, err = r.TenantsForGroups(t.Context(), []string{groupTeamOps})
		require.NoError(t, err)
		require.Equal(t, []string{tenantProdEU}, tenants)
	})
}

// A caller that goes away does not cancel the list the others wait for.
func TestTenantsForGroupsSurvivesACancelledCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		client := fake.NewSimpleDynamicClient(runtime.NewScheme(),
			grafanaOrg("ops", []string{groupTeamOps}, nil, nil, []string{tenantProdEU}))
		client.PrependReactor("list", grafanaOrgResource, func(k8stesting.Action) (bool, runtime.Object, error) {
			<-release
			return false, nil, nil
		})
		r := NewResolver(client)

		first, cancel := context.WithCancel(t.Context())
		firstErr := make(chan error, 1)
		go func() {
			_, err := r.TenantsForGroups(first, []string{groupTeamOps})
			firstErr <- err
		}()
		synctest.Wait()

		second := make(chan []string, 1)
		go func() {
			tenants, _ := r.TenantsForGroups(t.Context(), []string{groupTeamOps})
			second <- tenants
		}()
		synctest.Wait()

		cancel()
		require.ErrorIs(t, <-firstErr, context.Canceled)
		close(release)
		require.Equal(t, []string{tenantProdEU}, <-second)
	})
}

func TestTenantsForGroupsEmptyOrg(t *testing.T) {
	// Org with no spec should be skipped gracefully.
	empty := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "observability.giantswarm.io/v1alpha2",
			"kind":       "GrafanaOrganization",
			"metadata":   map[string]interface{}{nameKey: "empty-org"},
		},
	}
	r := newTestResolver(empty)

	tenants, err := r.TenantsForGroups(context.Background(), []string{"any-group"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tenants) != 0 {
		t.Errorf("expected 0 tenants for empty org, got %v", tenants)
	}
}

// --- NewResolver vs NewInClusterResolver ---

func TestNewResolver(t *testing.T) {
	fakeClient := fake.NewSimpleDynamicClient(runtime.NewScheme())
	r := NewResolver(fakeClient)
	if r == nil {
		t.Fatal("NewResolver returned nil")
	}
	if r.client != fakeClient {
		t.Error("NewResolver did not set client")
	}
}

// TestNewInClusterResolverOutsideCluster verifies that NewInClusterResolver
// returns an error when not running inside a Kubernetes cluster.
func TestNewInClusterResolverOutsideCluster(t *testing.T) {
	_, err := NewInClusterResolver()
	if err == nil {
		t.Error("expected error when not running in a cluster")
	}
}

// Verify the GVR constants are correct (regression guard).
func TestGrafanaOrgGVR(t *testing.T) {
	if grafanaOrgGVR.Group != "observability.giantswarm.io" {
		t.Errorf("unexpected group: %s", grafanaOrgGVR.Group)
	}
	if grafanaOrgGVR.Version != "v1alpha2" {
		t.Errorf("unexpected version: %s", grafanaOrgGVR.Version)
	}
	if grafanaOrgGVR.Resource != "grafanaorganizations" {
		t.Errorf("unexpected resource: %s", grafanaOrgGVR.Resource)
	}
}

// Groups carried by a forwarded Dex token are connector-prefixed per install
// (e.g. "customer:Panamax_User"). The resolver matches RBAC entries verbatim,
// so a GrafanaOrganization must list the prefixed form, and the bare
// (unprefixed) group must not grant access. This locks the prefixed-group flow
// from a forwarded Bearer JWT through to tenant resolution.
func TestTenantsForGroupsConnectorPrefixed(t *testing.T) {
	const prefixedGroup = "customer:Panamax_User"
	org := grafanaOrg("customer-org", []string{prefixedGroup}, nil, nil, []string{tenantProdEU})
	r := newTestResolver(org)

	tenants, err := r.TenantsForGroups(context.Background(), []string{prefixedGroup})
	if err != nil {
		t.Fatal(err)
	}
	if len(tenants) != 1 || tenants[0] != tenantProdEU {
		t.Fatalf("expected [%s] for prefixed group, got %v", tenantProdEU, tenants)
	}

	// The unprefixed group must not match the prefixed RBAC entry.
	tenants, err = r.TenantsForGroups(context.Background(), []string{"Panamax_User"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tenants) != 0 {
		t.Errorf("expected no tenants for unprefixed group, got %v", tenants)
	}
}

// Suppress unused import (metav1 needed for ListOptions reference in resolver.go)
var _ = metav1.ListOptions{}
