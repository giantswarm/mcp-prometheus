package tenancy

import (
	"fmt"

	"github.com/giantswarm/mcp-prometheus/internal/server"
)

// EnvStaticGroupMap is the environment variable with the group→tenants map of
// [ModeStatic], a JSON object.
const EnvStaticGroupMap = "TENANCY_STATIC_GROUP_MAP"

// Mode identifies which tenancy resolution strategy is active.
type Mode string

const (
	// ModeGrafanaOrganization resolves tenants via GrafanaOrganization CRDs in the
	// Kubernetes cluster. Requires in-cluster credentials and a ClusterRole granting
	// list on grafanaorganizations.
	ModeGrafanaOrganization Mode = "grafana-organization"

	// ModeStatic resolves tenants from a fixed configuration supplied at startup.
	// No Kubernetes access is required.
	//
	// Two sub-modes are available depending on how [NewResolverForMode] is called:
	//   - All-users: a fixed slice of tenant IDs is returned for every authenticated user.
	//   - Group-mapping: a map of group name → tenant IDs is used to collect tenants
	//     for the user's JWT groups, with results deduplicated and sorted.
	ModeStatic Mode = "static"

	// ModeNone performs no tenant resolution. OAuth still authenticates the
	// caller, but no tenant is derived from the identity and no X-Scope-OrgID
	// header is injected; an explicit org_id (tool parameter or
	// PROMETHEUS_ORGID) is passed through verbatim. Use this for a
	// single-tenant Prometheus that has no Mimir tenants.
	ModeNone Mode = "none"
)

// NewResolverForMode constructs the [server.TenancyResolver] for the given mode.
//
// For [ModeGrafanaOrganization] the resolver uses in-cluster Kubernetes credentials;
// staticTenants and groupMap are ignored.
//
// For [ModeStatic] a [StaticResolver] is returned: group-based with groupMap, or
// staticTenants for every authenticated user. Exactly one of the two must be set.
//
// For [ModeNone] a nil resolver is returned without error; callers treat a nil
// resolver as "no tenancy" and pass any explicit org_id through unchanged.
//
// The function name avoids a collision with the existing [NewResolver] constructor
// that accepts a dynamic Kubernetes client.
func NewResolverForMode(mode Mode, staticTenants []string, groupMap map[string][]string) (server.TenancyResolver, error) {
	switch mode {
	case ModeGrafanaOrganization:
		return NewInClusterResolver()
	case ModeStatic:
		switch {
		case len(staticTenants) == 0 && len(groupMap) == 0:
			return nil, fmt.Errorf("tenancy: static mode requires tenants: set --static-tenants for every authenticated user, or %s per group", EnvStaticGroupMap)
		case len(staticTenants) > 0 && len(groupMap) > 0:
			return nil, fmt.Errorf("tenancy: static mode takes --static-tenants, which grants every authenticated user, or %s, which grants per group, not both", EnvStaticGroupMap)
		}
		return NewStaticResolver(staticTenants, groupMap), nil
	case ModeNone:
		return nil, nil
	default:
		return nil, fmt.Errorf("tenancy: unknown mode %q (valid: %s, %s, %s)", mode,
			ModeGrafanaOrganization, ModeStatic, ModeNone)
	}
}
