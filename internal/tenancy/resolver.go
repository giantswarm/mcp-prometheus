package tenancy

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

const (
	grafanaOrgGroup    = "observability.giantswarm.io"
	grafanaOrgVersion  = "v1alpha2"
	grafanaOrgResource = "grafanaorganizations"

	// cacheTTL is how long the listed GrafanaOrganizations are served without
	// listing them again.
	cacheTTL = 60 * time.Second

	// maxStaleness is how long the last list still grants access while the
	// Kubernetes API fails. Past it every request is refused.
	maxStaleness = 5 * time.Minute

	// listTimeout bounds one list, which every waiting request shares.
	listTimeout = 10 * time.Second
)

// The types a GrafanaOrganization tenant carries (spec.tenants[*].types).
const (
	// TenantTypeData: the tenant holds metrics, logs and traces. Mimir's
	// querier federates such tenants in one request.
	TenantTypeData = "data"
	// TenantTypeAlerting: the tenant carries rules and an Alertmanager
	// configuration. Mimir's ruler and Alertmanager serve one tenant per
	// request.
	TenantTypeAlerting = "alerting"
)

var grafanaOrgGVR = schema.GroupVersionResource{
	Group:    grafanaOrgGroup,
	Version:  grafanaOrgVersion,
	Resource: grafanaOrgResource,
}

// Tenant is one Mimir tenant of a GrafanaOrganization with the types it
// carries.
type Tenant struct {
	Name  string
	Types []string
}

// HasType reports whether the tenant carries typ. A tenant that lists no
// types carries data only, the CRD's default.
func (t Tenant) HasType(typ string) bool {
	if len(t.Types) == 0 {
		return typ == TenantTypeData
	}
	return slices.Contains(t.Types, typ)
}

// organization is the part of a GrafanaOrganization that grants tenants.
type organization struct {
	groups  map[string]struct{}
	tenants []Tenant
}

// Resolver resolves Mimir tenant IDs for a user based on their group memberships
// and the GrafanaOrganization CRDs present in the cluster.
type Resolver struct {
	client dynamic.Interface
	group  singleflight.Group

	mu            sync.Mutex
	organizations []organization
	listedAt      time.Time
}

// NewInClusterResolver creates a Resolver using in-cluster service account credentials.
// Returns an error when called outside a Kubernetes cluster.
func NewInClusterResolver() (*Resolver, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("tenancy: load in-cluster config: %w", err)
	}
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("tenancy: create dynamic client: %w", err)
	}
	return NewResolver(client), nil
}

// NewResolver creates a Resolver from an existing dynamic client.
// Useful for testing or when a client is already available.
func NewResolver(client dynamic.Interface) *Resolver {
	return &Resolver{client: client}
}

// TenantsForGroups returns the names of every Mimir tenant accessible to a
// user that belongs to the given Dex groups, whatever the tenant's types: the
// set Mimir's querier federates.
//
// It finds the GrafanaOrganizations whose spec.rbac fields
// contain at least one of the user's groups, and collects the spec.tenants[*].name
// values from matching organisations.
//
// The result is deduplicated and sorted. An empty slice means the user has no
// access to any tenant (caller should return 403).
//
// The GrafanaOrganizations are listed at most once per [cacheTTL], whatever the
// groups, and concurrent requests share one list. While the Kubernetes API
// fails, the last list is used until it is [maxStaleness] old; then the call
// fails, so a revoked grant ends within that time.
func (r *Resolver) TenantsForGroups(ctx context.Context, groups []string) ([]string, error) {
	tenants, err := r.tenantsForGroups(ctx, groups)
	if err != nil {
		return nil, err
	}
	return names(tenants, func(Tenant) bool { return true }), nil
}

// AlertingTenantsForGroups returns the names of the tenants of
// [Resolver.TenantsForGroups] that carry alerting ([TenantTypeAlerting]): the
// ones the ruler and the Alertmanager may be read for. A tenant of type data
// only never joins them.
func (r *Resolver) AlertingTenantsForGroups(ctx context.Context, groups []string) ([]string, error) {
	tenants, err := r.tenantsForGroups(ctx, groups)
	if err != nil {
		return nil, err
	}
	return names(tenants, func(t Tenant) bool { return t.HasType(TenantTypeAlerting) }), nil
}

// names lists, in order, the names of the tenants keep accepts.
func names(tenants []Tenant, keep func(Tenant) bool) []string {
	out := make([]string, 0, len(tenants))
	for _, t := range tenants {
		if keep(t) {
			out = append(out, t.Name)
		}
	}
	return out
}

// tenantsForGroups collects the tenants of every organization that grants one
// of the groups, sorted by name. A tenant listed by several of them carries the
// union of their types.
func (r *Resolver) tenantsForGroups(ctx context.Context, groups []string) ([]Tenant, error) {
	organizations, err := r.listed(ctx)
	if err != nil {
		return nil, err
	}

	byName := make(map[string]*Tenant)
	for _, org := range organizations {
		if !slices.ContainsFunc(groups, func(g string) bool { _, ok := org.groups[g]; return ok }) {
			continue
		}
		for _, granted := range org.tenants {
			t, ok := byName[granted.Name]
			if !ok {
				t = &Tenant{Name: granted.Name}
				byName[granted.Name] = t
			}
			for _, typ := range granted.Types {
				if !slices.Contains(t.Types, typ) {
					t.Types = append(t.Types, typ)
				}
			}
		}
	}

	result := make([]Tenant, 0, len(byName))
	for _, t := range byName {
		result = append(result, *t)
	}
	slices.SortFunc(result, func(a, b Tenant) int { return strings.Compare(a.Name, b.Name) })
	return result, nil
}

// listed returns the organizations through the cache (see [Resolver.TenantsForGroups]).
func (r *Resolver) listed(ctx context.Context) ([]organization, error) {
	if organizations, ok := r.cached(cacheTTL); ok {
		return organizations, nil
	}
	list := r.group.DoChan("", func() (any, error) {
		// The list serves every waiting request, so one caller going away
		// does not cancel it.
		listCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), listTimeout)
		defer cancel()
		listedAt := time.Now()
		organizations, err := r.list(listCtx)
		if err != nil {
			if stale, ok := r.cached(maxStaleness); ok {
				return stale, nil
			}
			return nil, err
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		r.organizations, r.listedAt = organizations, listedAt
		return organizations, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-list:
		if result.Err != nil {
			return nil, result.Err
		}
		return result.Val.([]organization), nil
	}
}

// cached returns the last list if it is younger than maxAge.
func (r *Resolver) cached(maxAge time.Duration) ([]organization, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.listedAt.IsZero() || time.Since(r.listedAt) >= maxAge {
		return nil, false
	}
	return r.organizations, true
}

// list reads every GrafanaOrganization from the Kubernetes API.
func (r *Resolver) list(ctx context.Context) ([]organization, error) {
	list, err := r.client.Resource(grafanaOrgGVR).Namespace("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("tenancy: list grafanaorganizations: %w", err)
	}
	organizations := make([]organization, 0, len(list.Items))
	for i := range list.Items {
		spec, _ := list.Items[i].Object["spec"].(map[string]interface{})
		if spec == nil {
			continue
		}
		org := organization{groups: rbacGroups(spec["rbac"])}
		tenants, _ := spec["tenants"].([]interface{})
		for _, raw := range tenants {
			tenant, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if name, _ := tenant["name"].(string); name != "" {
				org.tenants = append(org.tenants, Tenant{Name: name, Types: tenantTypes(tenant["types"])})
			}
		}
		organizations = append(organizations, org)
	}
	return organizations, nil
}

// tenantTypes reads a tenant's spec.tenants[*].types. A tenant that lists
// none carries data only, the CRD's default.
func tenantTypes(raw interface{}) []string {
	list, _ := raw.([]interface{})
	types := make([]string, 0, len(list))
	for _, v := range list {
		if s, ok := v.(string); ok && s != "" {
			types = append(types, s)
		}
	}
	if len(types) == 0 {
		return []string{TenantTypeData}
	}
	return types
}

// rbacGroups is the set of groups in spec.rbac.{admins,editors,viewers}.
func rbacGroups(rbacRaw interface{}) map[string]struct{} {
	groups := make(map[string]struct{})
	rbac, _ := rbacRaw.(map[string]interface{})
	for _, field := range []string{"admins", "editors", "viewers"} {
		list, _ := rbac[field].([]interface{})
		for _, raw := range list {
			if group, ok := raw.(string); ok {
				groups[group] = struct{}{}
			}
		}
	}
	return groups
}

// SelectOrgIDs selects the tenants a request addresses, one X-Scope-OrgID
// value each, for an API that serves a single tenant per request: Mimir's
// Alertmanager and ruler.
//
// Any explicit override — including a pipe-separated multi-tenant selector —
// is validated against the caller's tenant list so that a user cannot reach
// tenants outside their GrafanaOrganization membership.
//
// Rules:
//   - len(tenants) == 0 → error (no tenant to address).
//   - override != "" → each pipe-separated part is validated; error if any
//     part is not in tenants. The parts are returned in their order, trimmed
//     and deduplicated.
//   - override == "" → every tenant, one request each.
func SelectOrgIDs(tenants []string, override string) ([]string, error) {
	if len(tenants) == 0 {
		return nil, fmt.Errorf("tenancy: user has no access to any tenant; access denied")
	}
	if override == "" {
		return slices.Clone(tenants), nil
	}

	allowed := make(map[string]struct{}, len(tenants))
	for _, t := range tenants {
		allowed[t] = struct{}{}
	}

	selected := make([]string, 0, len(tenants))
	for _, part := range strings.Split(override, "|") {
		part = strings.TrimSpace(part)
		if _, ok := allowed[part]; !ok {
			return nil, fmt.Errorf("tenancy: org_id part %q is not one of the tenants you may address here (%s)",
				part, strings.Join(tenants, ", "))
		}
		if !slices.Contains(selected, part) {
			selected = append(selected, part)
		}
	}
	return selected, nil
}

// SelectOrgID selects the Mimir X-Scope-OrgID value for a request against an
// API that federates tenants, the querier: the tenants of [SelectOrgIDs]
// joined with a pipe character (e.g. "tenant-a|tenant-b"), which Mimir
// queries all at once.
func SelectOrgID(tenants []string, override string) (string, error) {
	selected, err := SelectOrgIDs(tenants, override)
	if err != nil {
		return "", err
	}
	return strings.Join(selected, "|"), nil
}
