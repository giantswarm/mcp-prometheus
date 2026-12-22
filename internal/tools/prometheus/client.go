package prometheus

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/api"
	v1 "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/common/model"

	"github.com/giantswarm/mcp-prometheus/internal/server"
)

// orgIDRoundTripper adds Organization ID header to requests for multi-tenant setups
type orgIDRoundTripper struct {
	orgID string
	rt    http.RoundTripper
}

func (o *orgIDRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if o.orgID != "" {
		req.Header.Set("X-Scope-OrgID", o.orgID)
	}
	return o.rt.RoundTrip(req)
}

// basicAuthRoundTripper adds basic authentication to requests
type basicAuthRoundTripper struct {
	username string
	password string
	rt       http.RoundTripper
}

func (b *basicAuthRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req.SetBasicAuth(b.username, b.password)
	return b.rt.RoundTrip(req)
}

// bearerTokenRoundTripper adds bearer token authentication to requests
type bearerTokenRoundTripper struct {
	token string
	rt    http.RoundTripper
}

func (b *bearerTokenRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+b.token)
	return b.rt.RoundTrip(req)
}

// Client wraps the official Prometheus client with logging
type Client struct {
	client     v1.API
	apiClient  api.Client   // same base URL and round trippers as client, for endpoints v1.API does not cover fully
	httpClient *http.Client // for raw HTTP calls (health/ready endpoints)
	config     server.PrometheusConfig
	logger     *slog.Logger
}

// NewClient creates a new Prometheus client using the official client library.
// It returns an error for configuration problems (empty URL, unreadable CA
// file) rather than returning a partially initialised client that panics on
// first use.
func NewClient(config server.PrometheusConfig, logger *slog.Logger) (*Client, error) {
	logger.Debug("Creating new Prometheus client", "url", config.URL, "orgID", config.OrgID)

	if config.URL == "" {
		return nil, fmt.Errorf("prometheus URL is required")
	}

	baseURL, err := backendURL(config.URL)
	if err != nil {
		return nil, err
	}

	// Start with default transport, or a custom TLS transport when needed
	var roundTripper = http.DefaultTransport

	if config.TLSSkipVerify || config.TLSCACert != "" {
		tlsConfig := &tls.Config{
			InsecureSkipVerify: config.TLSSkipVerify, //nolint:gosec // intentional, operator-controlled
		}
		if config.TLSCACert != "" {
			caPEM, err := os.ReadFile(config.TLSCACert)
			if err != nil {
				return nil, fmt.Errorf("read CA certificate %q: %w", config.TLSCACert, err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(caPEM) {
				return nil, fmt.Errorf("parse CA certificate %q: file does not contain valid PEM data", config.TLSCACert)
			}
			tlsConfig.RootCAs = pool
			logger.Debug("Using custom CA certificate", "path", config.TLSCACert)
		}
		if config.TLSSkipVerify {
			logger.Warn("TLS certificate verification is disabled — do not use in production")
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = tlsConfig
		roundTripper = transport
	}

	// Add authentication layer
	if config.Token != "" {
		roundTripper = &bearerTokenRoundTripper{token: config.Token, rt: roundTripper}
		logger.Debug("Using bearer token authentication")
	} else if config.Username != "" && config.Password != "" {
		roundTripper = &basicAuthRoundTripper{username: config.Username, password: config.Password, rt: roundTripper}
		logger.Debug("Using basic authentication", "username", config.Username)
	} else {
		logger.Debug("No authentication configured")
	}

	// Add organization ID layer if specified
	if config.OrgID != "" {
		roundTripper = &orgIDRoundTripper{orgID: config.OrgID, rt: roundTripper}
		logger.Debug("Using organization ID", "orgID", config.OrgID)
	}

	roundTripper = &backendTransport{base: baseURL, transport: roundTripper}
	httpClient := &http.Client{Transport: roundTripper, CheckRedirect: rejectBackendRedirect}
	promClient, err := api.NewClient(api.Config{Address: config.URL, Client: httpClient})
	if err != nil {
		return nil, fmt.Errorf("create Prometheus API client for %q: %w", config.URL, err)
	}

	logger.Debug("Successfully created Prometheus client", "address", config.URL)

	return &Client{
		client:     v1.NewAPI(promClient),
		apiClient:  promClient,
		httpClient: &http.Client{Transport: roundTripper, Timeout: 10 * time.Second, CheckRedirect: rejectBackendRedirect},
		config:     config,
		logger:     logger,
	}, nil
}

// QueryResult represents the result of an instant query
type QueryResult struct {
	ResultType string      `json:"resultType"`
	Result     interface{} `json:"result"`
	Warnings   []string    `json:"warnings,omitempty"`
	Infos      []string    `json:"infos,omitempty"`
}

// ExecuteQuery executes an instant PromQL query
func (c *Client) ExecuteQuery(ctx context.Context, query string, timeParam string) (*QueryResult, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	var queryTime time.Time
	var err error

	if timeParam != "" {
		queryTime, err = parseTimeParam("time", timeParam)
		if err != nil {
			return nil, err
		}
	} else {
		queryTime = time.Now()
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	result, warnings, infos, err := c.client.Query(ctx, query, queryTime)
	if err != nil {
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}

	if len(warnings) > 0 {
		c.logger.Warn("Query returned warnings", "warnings", warnings)
	}

	if len(infos) > 0 {
		c.logger.Debug("Query returned info annotations", "infos", infos)
	}

	return &QueryResult{
		ResultType: result.Type().String(),
		Result:     result,
		Warnings:   warnings,
		Infos:      infos,
	}, nil
}

// ExecuteQueryWithOptions executes an instant PromQL query with additional options
func (c *Client) ExecuteQueryWithOptions(ctx context.Context, query string, timeParam string, options QueryOptions) (*QueryResult, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	var queryTime time.Time
	var err error

	if timeParam != "" {
		queryTime, err = parseTimeParam("time", timeParam)
		if err != nil {
			return nil, err
		}
	} else {
		queryTime = time.Now()
	}

	// Set timeout
	timeout := 30 * time.Second
	if options.Timeout != "" {
		parsedTimeout, err := parseDurationOption("timeout", options.Timeout)
		if err != nil {
			return nil, err
		}
		timeout = parsedTimeout
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Build API options
	var apiOptions []v1.Option
	if options.Limit != "" {
		limit, err := parseLimit(options.Limit)
		if err != nil {
			return nil, err
		}
		apiOptions = append(apiOptions, v1.WithLimit(limit))
	}
	if options.Stats != "" && options.Stats == "all" {
		apiOptions = append(apiOptions, v1.WithStats(v1.AllStatsValue))
	}
	if options.LookbackDelta != "" {
		delta, err := parseDurationOption("lookback_delta", options.LookbackDelta)
		if err != nil {
			return nil, err
		}
		apiOptions = append(apiOptions, v1.WithLookbackDelta(delta))
	}
	if timeout != 30*time.Second {
		apiOptions = append(apiOptions, v1.WithTimeout(timeout))
	}

	result, warnings, infos, err := c.client.Query(ctx, query, queryTime, apiOptions...)
	if err != nil {
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}

	if len(warnings) > 0 {
		c.logger.Warn("Query returned warnings", "warnings", warnings)
	}

	if len(infos) > 0 {
		c.logger.Debug("Query returned info annotations", "infos", infos)
	}

	return &QueryResult{
		ResultType: result.Type().String(),
		Result:     result,
		Warnings:   warnings,
		Infos:      infos,
	}, nil
}

// ExecuteRangeQuery executes a range PromQL query
func (c *Client) ExecuteRangeQuery(ctx context.Context, query, start, end, step string) (*QueryResult, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	// Parse start time
	startTime, err := parseTimeParam("start time", start)
	if err != nil {
		return nil, err
	}

	// Parse end time
	endTime, err := parseTimeParam("end time", end)
	if err != nil {
		return nil, err
	}

	// Parse step duration
	stepDuration, err := model.ParseDuration(step)
	if err != nil {
		return nil, fmt.Errorf("invalid step duration: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	queryRange := v1.Range{
		Start: startTime,
		End:   endTime,
		Step:  time.Duration(stepDuration),
	}

	result, warnings, infos, err := c.client.QueryRange(ctx, query, queryRange)
	if err != nil {
		return nil, fmt.Errorf("failed to execute range query: %w", err)
	}

	if len(warnings) > 0 {
		c.logger.Warn("Range query returned warnings", "warnings", warnings)
	}

	if len(infos) > 0 {
		c.logger.Debug("Range query returned info annotations", "infos", infos)
	}

	return &QueryResult{
		ResultType: result.Type().String(),
		Result:     result,
		Warnings:   warnings,
		Infos:      infos,
	}, nil
}

// ExecuteRangeQueryWithOptions executes a range PromQL query with additional options
func (c *Client) ExecuteRangeQueryWithOptions(ctx context.Context, query, start, end, step string, options QueryOptions) (*QueryResult, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	// Parse start time
	startTime, err := parseTimeParam("start time", start)
	if err != nil {
		return nil, err
	}

	// Parse end time
	endTime, err := parseTimeParam("end time", end)
	if err != nil {
		return nil, err
	}

	// Parse step duration
	stepDuration, err := model.ParseDuration(step)
	if err != nil {
		return nil, fmt.Errorf("invalid step duration: %w", err)
	}

	// Set timeout
	timeout := 60 * time.Second
	if options.Timeout != "" {
		parsedTimeout, err := parseDurationOption("timeout", options.Timeout)
		if err != nil {
			return nil, err
		}
		timeout = parsedTimeout
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	queryRange := v1.Range{
		Start: startTime,
		End:   endTime,
		Step:  time.Duration(stepDuration),
	}

	// Build API options
	var apiOptions []v1.Option
	if options.Limit != "" {
		limit, err := parseLimit(options.Limit)
		if err != nil {
			return nil, err
		}
		apiOptions = append(apiOptions, v1.WithLimit(limit))
	}
	if options.Stats != "" && options.Stats == "all" {
		apiOptions = append(apiOptions, v1.WithStats(v1.AllStatsValue))
	}
	if options.LookbackDelta != "" {
		delta, err := parseDurationOption("lookback_delta", options.LookbackDelta)
		if err != nil {
			return nil, err
		}
		apiOptions = append(apiOptions, v1.WithLookbackDelta(delta))
	}
	if timeout != 60*time.Second {
		apiOptions = append(apiOptions, v1.WithTimeout(timeout))
	}

	result, warnings, infos, err := c.client.QueryRange(ctx, query, queryRange, apiOptions...)
	if err != nil {
		return nil, fmt.Errorf("failed to execute range query: %w", err)
	}

	if len(warnings) > 0 {
		c.logger.Warn("Range query returned warnings", "warnings", warnings)
	}

	if len(infos) > 0 {
		c.logger.Debug("Range query returned info annotations", "infos", infos)
	}

	return &QueryResult{
		ResultType: result.Type().String(),
		Result:     result,
		Warnings:   warnings,
		Infos:      infos,
	}, nil
}

// parseTimeParam parses a time parameter given as an RFC3339 timestamp or as
// Unix seconds, integer or fractional, as the Prometheus API accepts. name is
// the parameter's name, used in the error message.
func parseTimeParam(name, value string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, nil
	}
	// maxUnixSeconds keeps int64 conversion safe; 1e12 seconds is about the year 33658.
	const maxUnixSeconds = 1e12
	if secs, err := strconv.ParseFloat(value, 64); err == nil && !math.IsNaN(secs) && math.Abs(secs) <= maxUnixSeconds {
		whole, frac := math.Modf(secs)
		return time.Unix(int64(whole), int64(math.Round(frac*1e9))), nil
	}
	return time.Time{}, fmt.Errorf("invalid %s %q: expected an RFC3339 timestamp such as 2024-01-01T00:00:00Z or Unix seconds such as 1704067200", name, value)
}

// parseLimit parses a limit option, which must be a non-negative integer.
func parseLimit(value string) (uint64, error) {
	limit, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid limit %q: expected a non-negative integer, e.g. 100", value)
	}
	return limit, nil
}

// parseDurationOption parses a duration option such as timeout or
// lookback_delta, which must be a Go duration string.
func parseDurationOption(name, value string) (time.Duration, error) {
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: expected a duration such as 30s, 5m or 1h", name, value)
	}
	return d, nil
}

// QueryOptions holds optional parameters for queries
type QueryOptions struct {
	Timeout       string
	Limit         string
	Stats         string
	LookbackDelta string
}

// MetricMetadata represents metadata for a metric
type MetricMetadata map[string]interface{}

// GetMetricMetadata gets metadata for a specific metric
func (c *Client) GetMetricMetadata(ctx context.Context, metric string) (MetricMetadata, error) {
	return c.GetMetricMetadataWithOptions(ctx, metric, MetricMetadataOptions{})
}

// MetricMetadataOptions holds optional parameters for getting metric metadata
type MetricMetadataOptions struct {
	Limit string
}

// GetMetricMetadataWithOptions gets metadata for a specific metric with options
func (c *Client) GetMetricMetadataWithOptions(ctx context.Context, metric string, options MetricMetadataOptions) (MetricMetadata, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	metadata, err := c.client.Metadata(ctx, metric, options.Limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get metric metadata: %w", err)
	}

	// Convert to our MetricMetadata format
	result := make(MetricMetadata)

	// The official client returns map[string][]v1.Metadata
	// We need to convert this to match our expected format
	for metricName, metadataList := range metadata {
		// Convert []v1.Metadata to []interface{}
		convertedList := make([]interface{}, len(metadataList))
		for i, md := range metadataList {
			convertedList[i] = map[string]interface{}{
				"type": md.Type,
				"help": md.Help,
				"unit": md.Unit,
			}
		}
		result[metricName] = convertedList
	}

	return result, nil
}

// TargetsResult represents the result of the targets API
type TargetsResult struct {
	ActiveTargets  []interface{} `json:"activeTargets"`
	DroppedTargets []interface{} `json:"droppedTargets"`
}

// GetTargets gets information about scrape targets
func (c *Client) GetTargets(ctx context.Context) (*TargetsResult, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	targets, err := c.client.Targets(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get targets: %w", err)
	}

	// Convert v1.TargetsResult to our TargetsResult format
	result := &TargetsResult{
		ActiveTargets:  make([]interface{}, len(targets.Active)),
		DroppedTargets: make([]interface{}, len(targets.Dropped)),
	}

	// Convert active targets
	for i, target := range targets.Active {
		result.ActiveTargets[i] = map[string]interface{}{
			"discoveredLabels":   target.DiscoveredLabels,
			"labels":             target.Labels,
			"scrapePool":         target.ScrapePool,
			"scrapeUrl":          target.ScrapeURL,
			"globalUrl":          target.GlobalURL,
			"lastError":          target.LastError,
			"lastScrape":         target.LastScrape,
			"lastScrapeDuration": target.LastScrapeDuration,
			"health":             target.Health,
		}
	}

	// Convert dropped targets
	for i, target := range targets.Dropped {
		result.DroppedTargets[i] = map[string]interface{}{
			"discoveredLabels": target.DiscoveredLabels,
		}
	}

	return result, nil
}

// LabelNamesResult represents the result of listing label names
type LabelNamesResult struct {
	LabelNames []string `json:"labelNames"`
	Warnings   []string `json:"warnings,omitempty"`
	Infos      []string `json:"infos,omitempty"`
}

// ListLabelNames gets all available label names
func (c *Client) ListLabelNames(ctx context.Context, options LabelOptions) (*LabelNamesResult, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var startTime, endTime time.Time
	var err error

	if options.StartTime != "" {
		startTime, err = parseTimeParam("start time", options.StartTime)
		if err != nil {
			return nil, err
		}
	}

	if options.EndTime != "" {
		endTime, err = parseTimeParam("end time", options.EndTime)
		if err != nil {
			return nil, err
		}
	}

	// Build API options
	var apiOptions []v1.Option
	if options.Limit != "" {
		limit, err := parseLimit(options.Limit)
		if err != nil {
			return nil, err
		}
		apiOptions = append(apiOptions, v1.WithLimit(limit))
	}

	labelNames, warnings, infos, err := c.client.LabelNames(ctx, options.Matches, startTime, endTime, apiOptions...)
	if err != nil {
		return nil, fmt.Errorf("failed to list label names: %w", err)
	}

	// Convert warnings to string slice
	warningStrs := make([]string, len(warnings))
	for i, w := range warnings {
		warningStrs[i] = string(w)
	}

	infoStrs := make([]string, len(infos))
	for i, n := range infos {
		infoStrs[i] = string(n)
	}

	// LabelNames returns model.LabelNames, so convert it to a plain string
	// slice to keep the JSON result shape stable.
	labelNameStrs := make([]string, len(labelNames))
	for i, n := range labelNames {
		labelNameStrs[i] = string(n)
	}

	return &LabelNamesResult{
		LabelNames: labelNameStrs,
		Warnings:   warningStrs,
		Infos:      infoStrs,
	}, nil
}

// LabelValuesResult represents the result of listing label values
type LabelValuesResult struct {
	LabelValues []string `json:"labelValues"`
	Warnings    []string `json:"warnings,omitempty"`
	Infos       []string `json:"infos,omitempty"`
}

// LabelOptions holds options for label-related queries
type LabelOptions struct {
	StartTime string
	EndTime   string
	Matches   []string
	Limit     string
}

// ListLabelValues gets values for a specific label
func (c *Client) ListLabelValues(ctx context.Context, label string, options LabelOptions) (*LabelValuesResult, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var startTime, endTime time.Time
	var err error

	if options.StartTime != "" {
		startTime, err = parseTimeParam("start time", options.StartTime)
		if err != nil {
			return nil, err
		}
	}

	if options.EndTime != "" {
		endTime, err = parseTimeParam("end time", options.EndTime)
		if err != nil {
			return nil, err
		}
	}

	// Build API options
	var apiOptions []v1.Option
	if options.Limit != "" {
		limit, err := parseLimit(options.Limit)
		if err != nil {
			return nil, err
		}
		apiOptions = append(apiOptions, v1.WithLimit(limit))
	}

	labelValues, warnings, infos, err := c.client.LabelValues(ctx, label, options.Matches, startTime, endTime, apiOptions...)
	if err != nil {
		return nil, fmt.Errorf("failed to list label values: %w", err)
	}

	// Convert to string slice
	values := make([]string, len(labelValues))
	for i, v := range labelValues {
		values[i] = string(v)
	}

	// Convert warnings to string slice
	warningStrs := make([]string, len(warnings))
	for i, w := range warnings {
		warningStrs[i] = string(w)
	}

	infoStrs := make([]string, len(infos))
	for i, n := range infos {
		infoStrs[i] = string(n)
	}

	return &LabelValuesResult{
		LabelValues: values,
		Warnings:    warningStrs,
		Infos:       infoStrs,
	}, nil
}

// SeriesResult represents the result of finding series
type SeriesResult struct {
	Series   []map[string]string `json:"series"`
	Warnings []string            `json:"warnings,omitempty"`
	Infos    []string            `json:"infos,omitempty"`
}

// SeriesOptions holds options for series queries
type SeriesOptions struct {
	StartTime string
	EndTime   string
	Limit     string
}

// FindSeries finds series by label matchers
func (c *Client) FindSeries(ctx context.Context, matches []string, options SeriesOptions) (*SeriesResult, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var startTime, endTime time.Time
	var err error

	if options.StartTime != "" {
		startTime, err = parseTimeParam("start time", options.StartTime)
		if err != nil {
			return nil, err
		}
	}

	if options.EndTime != "" {
		endTime, err = parseTimeParam("end time", options.EndTime)
		if err != nil {
			return nil, err
		}
	}

	// Build API options
	var apiOptions []v1.Option
	if options.Limit != "" {
		limit, err := parseLimit(options.Limit)
		if err != nil {
			return nil, err
		}
		apiOptions = append(apiOptions, v1.WithLimit(limit))
	}

	series, warnings, infos, err := c.client.Series(ctx, matches, startTime, endTime, apiOptions...)
	if err != nil {
		return nil, fmt.Errorf("failed to find series: %w", err)
	}

	// Convert to our format
	result := make([]map[string]string, len(series))
	for i, s := range series {
		result[i] = make(map[string]string)
		for k, v := range s {
			result[i][string(k)] = string(v)
		}
	}

	// Convert warnings to string slice
	warningStrs := make([]string, len(warnings))
	for i, w := range warnings {
		warningStrs[i] = string(w)
	}

	infoStrs := make([]string, len(infos))
	for i, n := range infos {
		infoStrs[i] = string(n)
	}

	return &SeriesResult{
		Series:   result,
		Warnings: warningStrs,
		Infos:    infoStrs,
	}, nil
}

// Rule types accepted by the "type" filter of GET /api/v1/rules.
const (
	RuleTypeAlert  = "alert"
	RuleTypeRecord = "record"
)

// rulesEndpoint is the Prometheus HTTP API path for rule groups, and the
// names of its query parameters.
const (
	rulesEndpoint = "/api/v1/rules"

	rulesQueryType          = "type"
	rulesQueryRuleName      = "rule_name[]"
	rulesQueryRuleGroup     = "rule_group[]"
	rulesQueryFile          = "file[]"
	rulesQueryExcludeAlerts = "exclude_alerts"
)

// RulesOptions narrows a GetRules call. Every field maps onto a query
// parameter of GET /api/v1/rules that both Prometheus and the Mimir ruler
// honour; zero values send nothing, so the empty struct returns every rule
// group. match[] is deliberately not exposed: the Mimir ruler (3.1) accepts
// and ignores it, which would make a "filtered" result silently complete.
type RulesOptions struct {
	// Type restricts the result to alerting (RuleTypeAlert) or recording
	// (RuleTypeRecord) rules. Empty returns both.
	Type string
	// RuleNames keeps only rules with one of these exact names (rule_name[]).
	RuleNames []string
	// RuleGroups keeps only rule groups with one of these names (rule_group[]).
	RuleGroups []string
	// Files keeps only rule groups loaded from these files (file[]). On Mimir
	// the file is the rule namespace.
	Files []string
	// ExcludeAlerts drops the active alerts embedded in alerting rules
	// (exclude_alerts=true), which shrinks the response considerably.
	ExcludeAlerts bool
}

// queryValues encodes the options as /api/v1/rules query parameters.
func (o RulesOptions) queryValues() (url.Values, error) {
	q := url.Values{}
	switch o.Type {
	case "":
	case RuleTypeAlert, RuleTypeRecord:
		q.Set(rulesQueryType, o.Type)
	default:
		return nil, fmt.Errorf("invalid rule type %q: must be %q or %q", o.Type, RuleTypeAlert, RuleTypeRecord)
	}
	for _, n := range o.RuleNames {
		q.Add(rulesQueryRuleName, n)
	}
	for _, g := range o.RuleGroups {
		q.Add(rulesQueryRuleGroup, g)
	}
	for _, f := range o.Files {
		q.Add(rulesQueryFile, f)
	}
	if o.ExcludeAlerts {
		q.Set(rulesQueryExcludeAlerts, strconv.FormatBool(true))
	}
	return q, nil
}

// GetRules gets recording and alerting rules, narrowed by options.
//
// client_golang's v1.API.Rules only forwards match[] and none of these
// filters, so the request is built by hand against the same api.Client (same
// base path, authentication and X-Scope-OrgID round trippers) and decoded into
// the library's RulesResult.
func (c *Client) GetRules(ctx context.Context, options RulesOptions) (interface{}, error) {
	if c.apiClient == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	q, err := options.queryValues()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	u := c.apiClient.URL(rulesEndpoint, nil)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create rules request: %w", err)
	}

	resp, body, err := c.apiClient.Do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to get rules: %w", err)
	}
	data, err := unwrapAPIResponse(resp, body)
	if err != nil {
		return nil, fmt.Errorf("failed to get rules: %w", err)
	}

	var rules v1.RulesResult
	if err := json.Unmarshal(data, &rules); err != nil {
		return nil, fmt.Errorf("failed to decode rules: %w", err)
	}

	return rules, nil
}

// unwrapAPIResponse extracts the "data" member of a Prometheus HTTP API
// envelope, or converts an error envelope / non-2xx status into a *v1.Error
// so callers see the same "errorType: message" wording as for every other
// v1.API call (e.g. "bad_data: no valid org id found").
func unwrapAPIResponse(resp *http.Response, body []byte) (json.RawMessage, error) {
	var env struct {
		Status    string          `json:"status"`
		Data      json.RawMessage `json:"data"`
		ErrorType v1.ErrorType    `json:"errorType"`
		Error     string          `json:"error"`
	}
	if jsonErr := json.Unmarshal(body, &env); jsonErr != nil {
		if resp.StatusCode/100 != 2 {
			return nil, &v1.Error{
				Type:   httpErrorType(resp.StatusCode),
				Msg:    fmt.Sprintf("bad response code %d", resp.StatusCode),
				Detail: string(body),
			}
		}
		return nil, &v1.Error{Type: v1.ErrBadResponse, Msg: jsonErr.Error()}
	}
	if env.Status != "success" {
		typ := env.ErrorType
		if typ == "" {
			typ = httpErrorType(resp.StatusCode)
		}
		msg := env.Error
		if msg == "" {
			msg = fmt.Sprintf("bad response code %d", resp.StatusCode)
		}
		return nil, &v1.Error{Type: typ, Msg: msg, Detail: string(body)}
	}
	return env.Data, nil
}

// httpErrorType classifies an HTTP status the way client_golang does.
func httpErrorType(code int) v1.ErrorType {
	switch code / 100 {
	case 4:
		return v1.ErrClient
	case 5:
		return v1.ErrServer
	default:
		return v1.ErrBadResponse
	}
}

// GetAlerts gets active alerts
func (c *Client) GetAlerts(ctx context.Context) (interface{}, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	alerts, err := c.client.Alerts(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get alerts: %w", err)
	}

	return alerts, nil
}

// GetAlertManagers gets AlertManager discovery info
func (c *Client) GetAlertManagers(ctx context.Context) (interface{}, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	alertManagers, err := c.client.AlertManagers(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get alert managers: %w", err)
	}

	return alertManagers, nil
}

// GetConfig gets Prometheus configuration
func (c *Client) GetConfig(ctx context.Context) (interface{}, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	config, err := c.client.Config(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get config: %w", err)
	}

	return config, nil
}

// GetFlags gets runtime flags
func (c *Client) GetFlags(ctx context.Context) (interface{}, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	flags, err := c.client.Flags(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get flags: %w", err)
	}

	return flags, nil
}

// GetBuildInfo gets build information
func (c *Client) GetBuildInfo(ctx context.Context) (interface{}, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	buildInfo, err := c.client.Buildinfo(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get build info: %w", err)
	}

	return buildInfo, nil
}

// GetRuntimeInfo gets runtime information
func (c *Client) GetRuntimeInfo(ctx context.Context) (interface{}, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	runtimeInfo, err := c.client.Runtimeinfo(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get runtime info: %w", err)
	}

	return runtimeInfo, nil
}

// GetTSDBStats gets TSDB cardinality statistics
func (c *Client) GetTSDBStats(ctx context.Context, options TSDBOptions) (interface{}, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	// Build API options
	var apiOptions []v1.Option
	if options.Limit != "" {
		limit, err := parseLimit(options.Limit)
		if err != nil {
			return nil, err
		}
		apiOptions = append(apiOptions, v1.WithLimit(limit))
	}

	tsdbStats, err := c.client.TSDB(ctx, apiOptions...)
	if err != nil {
		return nil, fmt.Errorf("failed to get TSDB stats: %w", err)
	}

	return tsdbStats, nil
}

// TSDBOptions holds options for TSDB queries
type TSDBOptions struct {
	Limit string
}

// QueryExemplars queries exemplars for traces
func (c *Client) QueryExemplars(ctx context.Context, query, start, end string) (interface{}, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	// Parse start time
	startTime, err := parseTimeParam("start time", start)
	if err != nil {
		return nil, err
	}

	// Parse end time
	endTime, err := parseTimeParam("end time", end)
	if err != nil {
		return nil, err
	}

	exemplars, err := c.client.QueryExemplars(ctx, query, startTime, endTime)
	if err != nil {
		return nil, fmt.Errorf("failed to query exemplars: %w", err)
	}

	return exemplars, nil
}

// HealthStatus represents the result of a readiness check
type HealthStatus struct {
	Ready      bool   `json:"ready"`
	StatusCode int    `json:"statusCode"`
	Message    string `json:"message"`
}

// CheckReady checks whether the Prometheus/Mimir server is ready to serve traffic.
//
// It first tries GET /-/ready against the scheme+host of the configured URL
// (the Prometheus standard endpoint). If that returns 404 — as happens with
// the Mimir nginx gateway, which only exposes GET /ready at the root — it
// falls back to GET /ready on the same base URL.
//
// Using the scheme+host (not the full path) avoids the common misconfiguration
// where PROMETHEUS_URL is set to http://mimir-gateway/prometheus and appending
// /-/ready produces .../prometheus/-/ready, which the Mimir gateway has no
// route for.
func (c *Client) CheckReady(ctx context.Context) (*HealthStatus, error) {
	if c.httpClient == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	parsed, err := url.Parse(c.config.URL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse Prometheus URL: %w", err)
	}
	base := parsed.Scheme + "://" + parsed.Host

	status, err := c.doReadyCheck(ctx, base+"/-/ready")
	if err != nil {
		return nil, err
	}
	// 404 means the Prometheus-standard endpoint doesn't exist; try the Mimir
	// nginx gateway endpoint instead.
	if status.StatusCode == http.StatusNotFound {
		c.logger.Debug("/-/ready returned 404, falling back to /ready (Mimir gateway)")
		return c.doReadyCheck(ctx, base+"/ready")
	}
	return status, nil
}

// doReadyCheck performs a single GET request to the given readiness URL.
func (c *Client) doReadyCheck(ctx context.Context, readyURL string) (*HealthStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, readyURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create readiness check request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("readiness check request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if err != nil {
		c.logger.Warn("Failed to read readiness response body", "error", err)
	}
	return &HealthStatus{
		Ready:      resp.StatusCode == http.StatusOK,
		StatusCode: resp.StatusCode,
		Message:    strings.TrimSpace(string(body)),
	}, nil
}

// GetTargetsMetadata gets metadata about metrics from specific targets
func (c *Client) GetTargetsMetadata(ctx context.Context, matchTarget, metric, limit string) (interface{}, error) {
	if c.client == nil {
		return nil, fmt.Errorf("prometheus client not initialized")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	targetsMetadata, err := c.client.TargetsMetadata(ctx, matchTarget, metric, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get targets metadata: %w", err)
	}

	return targetsMetadata, nil
}
