package prometheus

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/giantswarm/mcp-prometheus/internal/server"
)

// wireResult is a tool result as a client receives it.
type wireResult struct {
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

func (r wireResult) text(t *testing.T) string {
	t.Helper()
	require.Len(t, r.Content, 1)
	return r.Content[0].Text
}

// structuredServer serves every tool, validating results against the declared
// output schemas, in front of a backend answering each request with data (an
// error envelope when data is empty); envelope adds members next to data.
func structuredServer(t *testing.T, data string, envelope ...string) *mcpserver.MCPServer {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if data == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"status":"error","errorType":"bad_data","error":"parse error"}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"status":"success",%s"data":%s}`, strings.Join(envelope, ""), data)
	}))
	t.Cleanup(backend.Close)

	sc, err := server.NewServerContext(context.Background(),
		server.WithPrometheusConfig(server.PrometheusConfig{URL: backend.URL}),
		server.WithSlogLogger(discardLogger()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sc.Shutdown() })

	s := mcpserver.NewMCPServer("test", "1.0.0",
		mcpserver.WithInputSchemaValidation(), mcpserver.WithOutputSchemaValidation())
	require.NoError(t, RegisterPrometheusTools(s, sc))
	return s
}

// callOverWire dispatches a tools/call through the server and decodes the
// JSON the client would read.
func callOverWire(t *testing.T, s *mcpserver.MCPServer, tool, args string) wireResult {
	t.Helper()
	msg := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, tool, args)
	out, err := json.Marshal(s.HandleMessage(context.Background(), []byte(msg)))
	require.NoError(t, err)
	var response struct {
		Result *wireResult `json:"result"`
	}
	require.NoError(t, json.Unmarshal(out, &response))
	require.NotNil(t, response.Result, "no result: %s", out)
	return *response.Result
}

const (
	toolListLabelNames  = "list_label_names"
	toolListLabelValues = "list_label_values"
	toolFindSeries      = "find_series"

	queryArgs  = `{"query":"up"}`
	rangeArgs  = `{"query":"up","start":"1700000000","end":"1700000060","step":"1m"}`
	namesArgs  = `{}`
	valuesArgs = `{"label":"job"}`
	seriesArgs = `{"matches":["up"]}`

	unlimitedArgs = `{"query":"up","unlimited":"true"}`

	queryText = "Query executed successfully.\nResult Type: %s\nResult: %s"
	notes     = `"warnings":["results truncated due to limit"],"infos":["note"],`
)

// The expected texts are what the tools printed before they answered with
// structuredContent.
func TestStructuredContentAndUnchangedText(t *testing.T) {
	// Answers over the text's cap or list length.
	long := strings.Repeat("x", MaxResultLength)
	longData := `{"resultType":"vector","result":[{"metric":{"job":"` + long + `"},"value":[1700000000,"1"]}]}`
	longText := fmt.Sprintf(queryText, "vector", `{job="`+long+`"} => 1 @[1700000000]`)

	values := make([]string, maxListedLabelValues+1)
	valuesText := fmt.Sprintf("Found %d values for label 'job':\n", len(values))
	for i := range values {
		values[i] = "v"
		if i < maxListedLabelValues {
			valuesText += fmt.Sprintf("%d. v\n", i+1)
		}
	}
	valuesText += "... and 1 more values\n"
	valuesData, err := json.Marshal(values)
	require.NoError(t, err)

	cases := []struct {
		name           string
		tool           string
		args           string
		data           string
		envelope       string
		wantText       string
		wantStructured string // empty: the backend's data; "-": see the cap tests
	}{
		{
			name: "text over the cap", tool: toolExecuteQuery, args: queryArgs, data: longData,
			wantText:       truncateWithAdvice(longText, TruncationAdvice),
			wantStructured: "-",
		},
		{
			name: "unlimited", tool: toolExecuteQuery, args: unlimitedArgs, data: longData,
			wantText: "⚠️  WARNING: Unlimited output enabled - this response may be very large and could impact performance.\n\n" +
				longText,
		},
		{
			name: "query warnings", tool: toolExecuteQuery, args: queryArgs,
			data: `{"resultType":"vector","result":[]}`, envelope: notes,
			wantText:       fmt.Sprintf(queryText, "vector", ""),
			wantStructured: `{"resultType":"vector","result":[],` + strings.TrimSuffix(notes, ",") + "}",
		},
		{
			name: "range query warnings with unlimited", tool: toolExecuteRangeQuery,
			args: `{"query":"up","start":"1700000000","end":"1700000060","step":"1m","unlimited":"true"}`,
			data: `{"resultType":"matrix","result":[]}`, envelope: notes,
			wantText: "⚠️  WARNING: Unlimited output enabled - this response may be very large and could impact performance.\n\n" +
				fmt.Sprintf(queryText, "matrix", ""),
			wantStructured: `{"resultType":"matrix","result":[],` + strings.TrimSuffix(notes, ",") + "}",
		},
		{
			name: "query with options warnings", tool: toolExecuteQuery, args: `{"query":"up","limit":"2"}`,
			data: `{"resultType":"scalar","result":[1700000000,"1"]}`, envelope: notes,
			wantText:       fmt.Sprintf(queryText, "scalar", "scalar: 1 @[1700000000]"),
			wantStructured: `{"resultType":"scalar","result":[1700000000,"1"],` + strings.TrimSuffix(notes, ",") + "}",
		},
		{
			name: "range query with options warnings", tool: toolExecuteRangeQuery,
			args: `{"query":"up","start":"1700000000","end":"1700000060","step":"1m","limit":"2"}`,
			data: `{"resultType":"matrix","result":[]}`, envelope: notes,
			wantText:       fmt.Sprintf(queryText, "matrix", ""),
			wantStructured: `{"resultType":"matrix","result":[],` + strings.TrimSuffix(notes, ",") + "}",
		},
		{
			name: "listing warnings", tool: toolListLabelNames, args: namesArgs, data: `["job"]`, envelope: notes,
			wantText:       "Found 1 label names:\n1. job\n\nWarnings: [results truncated due to limit]\nInfo: [note]",
			wantStructured: `{"result":["job"],` + strings.TrimSuffix(notes, ",") + "}",
		},
		{
			name: "more values than listed", tool: toolListLabelValues, args: valuesArgs, data: string(valuesData),
			wantText:       valuesText,
			wantStructured: "-",
		},
		{
			name: "instant vector with special values",
			tool: toolExecuteQuery, args: queryArgs,
			data: `{"resultType":"vector","result":[{"metric":{"job":"a"},"value":[1700000000,"NaN"]},` +
				`{"metric":{"job":"b"},"value":[1700000000,"+Inf"]},{"metric":{"job":"c"},"value":[1700000000.5,"-Inf"]}]}`,
			wantText: fmt.Sprintf(queryText, "vector",
				"{job=\"a\"} => NaN @[1700000000]\n{job=\"b\"} => +Inf @[1700000000]\n{job=\"c\"} => -Inf @[1700000000.5]"),
		},
		{
			name: "empty vector", tool: toolExecuteQuery, args: queryArgs,
			data:     `{"resultType":"vector","result":[]}`,
			wantText: fmt.Sprintf(queryText, "vector", ""),
		},
		{
			name: "scalar", tool: toolExecuteQuery, args: queryArgs,
			data:     `{"resultType":"scalar","result":[1700000000,"NaN"]}`,
			wantText: fmt.Sprintf(queryText, "scalar", "scalar: NaN @[1700000000]"),
		},
		{
			name: "matrix", tool: toolExecuteRangeQuery, args: rangeArgs,
			data: `{"resultType":"matrix","result":[{"metric":{"job":"a"},"values":[[1700000000,"1"],[1700000060,"NaN"]]}]}`,
			wantText: fmt.Sprintf(queryText, "matrix",
				"{job=\"a\"} =>\n1 @[1700000000]\nNaN @[1700000060]"),
		},
		{
			name: "names", tool: toolListLabelNames, args: namesArgs,
			data:           `["__name__","job"]`,
			wantText:       "Found 2 label names:\n1. __name__\n2. job\n",
			wantStructured: `{"result":["__name__","job"]}`,
		},
		{
			name: labelValuesCase, tool: toolListLabelValues, args: valuesArgs,
			data:           `["a","b"]`,
			wantText:       "Found 2 values for label 'job':\n1. a\n2. b\n",
			wantStructured: `{"result":["a","b"]}`,
		},
		{
			name: "no label values", tool: toolListLabelValues, args: valuesArgs,
			data:           `[]`,
			wantText:       "No values found for label 'job'",
			wantStructured: `{"result":[]}`,
		},
		{
			name: seriesCase, tool: toolFindSeries, args: seriesArgs,
			data:           `[{"__name__":"up","job":"a"}]`,
			wantText:       "Found 1 series:\n1. map[__name__:up job:a]\n",
			wantStructured: `{"result":[{"__name__":"up","job":"a"}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := callOverWire(t, structuredServer(t, tc.data, tc.envelope), tc.tool, tc.args)
			require.False(t, res.IsError, res.text(t))
			assert.Equal(t, tc.wantText, res.text(t))
			switch want := tc.wantStructured; want {
			case "-":
			case "":
				assert.JSONEq(t, tc.data, string(res.StructuredContent))
			default:
				assert.JSONEq(t, want, string(res.StructuredContent))
			}
		})
	}
}

func TestErrorResultsCarryNoStructuredContent(t *testing.T) {
	cases := map[string]string{
		toolExecuteQuery:      queryArgs,
		toolExecuteRangeQuery: rangeArgs,
		toolListLabelNames:    namesArgs,
		toolListLabelValues:   valuesArgs,
		toolFindSeries:        seriesArgs,
	}
	for tool, args := range cases {
		t.Run(tool, func(t *testing.T) {
			res := callOverWire(t, structuredServer(t, ""), tool, args)
			assert.True(t, res.IsError)
			assert.Contains(t, res.text(t), "parse error")
			assert.Empty(t, res.StructuredContent)
		})
	}
}

// If client_golang starts to decode string results, queryOutputSchema has to
// allow them.
func TestStringResultIsAnError(t *testing.T) {
	backend := structuredServer(t, `{"resultType":"string","result":[1700000000,"foo"]}`)
	res := callOverWire(t, backend, toolExecuteQuery, `{"query":"\"foo\""}`)
	assert.True(t, res.IsError)
	assert.Contains(t, res.text(t), `unexpected value type "string"`)
	assert.Empty(t, res.StructuredContent)
}

func TestOutputSchemasDeclaredAndEnforced(t *testing.T) {
	for _, tool := range []string{toolExecuteQuery, toolExecuteRangeQuery, toolListLabelNames, toolListLabelValues, toolFindSeries} {
		schema := registeredTool(t, tool).RawOutputSchema
		require.NotEmpty(t, schema, tool)

		// The server skips validation for a schema it cannot compile, so make
		// sure each one rejects a result that does not match it.
		s := mcpserver.NewMCPServer("test", "1.0.0", mcpserver.WithOutputSchemaValidation())
		s.AddTool(mcp.NewTool("probe", mcp.WithRawOutputSchema(schema)),
			func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return mcp.NewToolResultStructured(map[string]any{"result": "not an array"}, "text"), nil
			})
		assert.True(t, callOverWire(t, s, "probe", "{}").IsError, tool)
	}
}

// capped is structuredContent with its entries left encoded.
type capped struct {
	ResultType string            `json:"resultType"`
	Result     []json.RawMessage `json:"result"`
	Truncated  *truncation       `json:"truncated"`
	Warnings   []string          `json:"warnings"`
}

func decodeCapped(t *testing.T, res wireResult) capped {
	t.Helper()
	require.False(t, res.IsError, res.text(t))
	var got capped
	require.NoError(t, json.Unmarshal(res.StructuredContent, &got))
	return got
}

func TestStructuredContentCap(t *testing.T) {
	const total = 2000
	series := make([]string, total)
	for i := range series {
		series[i] = fmt.Sprintf(`{"metric":{"instance":"host-%05d"},"value":[1700000000,"1"]}`, i)
	}
	vector := `{"resultType":"vector","result":[` + strings.Join(series, ",") + `]}`

	t.Run("query is cut to whole series", func(t *testing.T) {
		res := callOverWire(t, structuredServer(t, vector), toolExecuteQuery, queryArgs)
		assert.Contains(t, res.text(t), "RESULT TRUNCATED")
		assert.LessOrEqual(t, len(res.StructuredContent), MaxResultLength)
		got := decodeCapped(t, res)
		require.NotNil(t, got.Truncated)
		assert.Equal(t, "vector", got.ResultType)
		assert.Equal(t, total, got.Truncated.Total)
		assert.Equal(t, total, len(got.Result)+got.Truncated.Omitted)
		assert.Equal(t, "result over 50000 bytes", got.Truncated.Reason)
		assert.Contains(t, got.Truncated.Narrow, "unlimited")
		require.NotEmpty(t, got.Result)
		assert.JSONEq(t, series[len(got.Result)-1], string(got.Result[len(got.Result)-1]))
	})

	t.Run("unlimited lifts the cap", func(t *testing.T) {
		res := callOverWire(t, structuredServer(t, vector), toolExecuteQuery,
			unlimitedArgs)
		got := decodeCapped(t, res)
		assert.Nil(t, got.Truncated)
		assert.Len(t, got.Result, total)
	})

	t.Run("range query is cut to whole series", func(t *testing.T) {
		streams := make([]string, total)
		for i := range streams {
			streams[i] = fmt.Sprintf(`{"metric":{"instance":"host-%05d"},"values":[[1700000000,"1"]]}`, i)
		}
		data := `{"resultType":"matrix","result":[` + strings.Join(streams, ",") + `]}`
		res := callOverWire(t, structuredServer(t, data), toolExecuteRangeQuery, rangeArgs)
		assert.LessOrEqual(t, len(res.StructuredContent), MaxResultLength)
		got := decodeCapped(t, res)
		require.NotNil(t, got.Truncated)
		assert.Equal(t, total, len(got.Result)+got.Truncated.Omitted)
	})

	t.Run("an entry over the cap ends the result", func(t *testing.T) {
		data := `{"resultType":"vector","result":[{"metric":{"job":"` + strings.Repeat("x", MaxResultLength) +
			`"},"value":[1700000000,"1"]},` + series[0] + `]}`
		got := decodeCapped(t, callOverWire(t, structuredServer(t, data), toolExecuteQuery, queryArgs))
		assert.NotNil(t, got.Result)
		assert.Empty(t, got.Result)
		require.NotNil(t, got.Truncated)
		assert.Equal(t, 2, got.Truncated.Omitted)
	})

	t.Run("huge warnings leave room for the data", func(t *testing.T) {
		warnings := make([]string, 100)
		for i := range warnings {
			warnings[i] = strings.Repeat("<é", MaxResultLength/10)
		}
		encoded, err := json.Marshal(warnings)
		require.NoError(t, err)
		envelope := `"warnings":` + string(encoded) + `,"infos":` + string(encoded) + `,`
		res := callOverWire(t, structuredServer(t, vector, envelope), toolExecuteQuery, queryArgs)
		assert.LessOrEqual(t, len(res.StructuredContent), MaxResultLength)
		got := decodeCapped(t, res)
		assert.NotEmpty(t, got.Result)
		require.Len(t, got.Warnings, maxNotes)
		assert.Equal(t, "... and 91 more", got.Warnings[maxNotes-1])
		assert.LessOrEqual(t, len(got.Warnings[0]), maxNoteLen+len("..."))

		res = callOverWire(t, structuredServer(t, `["job"]`, envelope), toolListLabelNames, namesArgs)
		assert.LessOrEqual(t, len(res.StructuredContent), MaxResultLength)
		got = decodeCapped(t, res)
		assert.Len(t, got.Result, 1)
		assert.Len(t, got.Warnings, maxNotes)

		got = decodeCapped(t, callOverWire(t, structuredServer(t, vector, envelope), toolExecuteQuery, unlimitedArgs))
		assert.Equal(t, warnings, got.Warnings)
	})

	values := make([]string, 20000)
	sets := make([]string, len(values))
	for i := range values {
		values[i] = fmt.Sprintf("metric_%05d", i)
		sets[i] = fmt.Sprintf(`{"__name__":%q}`, values[i])
	}
	encoded, err := json.Marshal(values)
	require.NoError(t, err)
	valuesData, seriesData := string(encoded), "["+strings.Join(sets, ",")+"]"

	const overSize = "result over 50000 bytes"
	for _, tc := range []struct {
		name, tool, data, args, reason string
		want                           int // 0: whatever fits the size cap
	}{
		{"names", toolListLabelNames, valuesData, namesArgs, overSize, 0},
		{"label values, default", toolListLabelValues, valuesData, valuesArgs, "default limit 100", maxListedLabelValues},
		{"label values, limit 0", toolListLabelValues, valuesData, `{"label":"job","limit":"0"}`, "default limit 100", maxListedLabelValues},
		{"label values, high limit", toolListLabelValues, valuesData, `{"label":"job","limit":"20000"}`, overSize, 0},
		{"series, default", toolFindSeries, seriesData, seriesArgs, "default limit 50", maxListedSeries},
		// The backend here ignores limit, so the cut is the tool's own.
		{"series, limit", toolFindSeries, seriesData, `{"matches":["up"],"limit":"7"}`, "limit 7", 7},
	} {
		t.Run("listing: "+tc.name, func(t *testing.T) {
			res := callOverWire(t, structuredServer(t, tc.data), tc.tool, tc.args)
			assert.LessOrEqual(t, len(res.StructuredContent), MaxResultLength)
			got := decodeCapped(t, res)
			require.NotNil(t, got.Truncated)
			assert.Equal(t, tc.reason, got.Truncated.Reason)
			assert.Equal(t, listingNarrowing, got.Truncated.Narrow)
			assert.NotContains(t, got.Truncated.Narrow, "unlimited")
			assert.Equal(t, len(values), len(got.Result)+got.Truncated.Omitted)
			if tc.want > 0 {
				assert.Len(t, got.Result, tc.want)
			}
		})
	}
}

func TestBoundNotes(t *testing.T) {
	notes := strings.Split("abcdefghijk", "")
	assert.Equal(t, notes[:maxNotes], boundNotes(notes[:maxNotes]))
	assert.Equal(t, append(strings.Split("abcdefghi", ""), "... and 2 more"), boundNotes(notes))

	// The cut falls inside the 100th three-byte character, which goes whole.
	assert.Equal(t, []string{"b" + strings.Repeat("€", 99) + "..."}, boundNotes([]string{"b" + strings.Repeat("€", 200)}))
}

// Every size bound around the whole answer keeps the encoding within it, cuts
// only an answer that does not fit, and keeps every entry that does.
func TestCappedDataBounds(t *testing.T) {
	entries := []string{strings.Repeat("a", 100), strings.Repeat("b", 100), strings.Repeat("c", 100)}
	whole, err := json.Marshal(structuredData{Result: entries})
	require.NoError(t, err)

	for _, maxEntries := range []int{0, 2} {
		for maxLen := 200; maxLen <= len(whole)+150; maxLen++ {
			data, err := cappedData(structuredData{}, entries, maxEntries, "count", maxLen, "narrow")
			require.NoError(t, err)
			out, err := json.Marshal(data)
			require.NoError(t, err)
			require.LessOrEqual(t, len(out), maxLen, "maxEntries %d, maxLen %d: %s", maxEntries, maxLen, out)
			if maxEntries == 0 {
				require.Equal(t, maxLen < len(whole), data.Truncated != nil, "maxLen %d", maxLen)
			}

			// One more entry, where maxEntries allows it, would not fit.
			kept, ok := data.Result.([]json.RawMessage)
			if !ok || len(kept) == len(entries) || len(kept) == maxEntries {
				continue
			}
			more := structuredData{Result: entries[:len(kept)+1]}
			if omitted := len(entries) - len(kept) - 1; omitted > 0 {
				marker := *data.Truncated
				marker.Omitted = omitted
				more.Truncated = &marker
			}
			out, err = json.Marshal(more)
			require.NoError(t, err)
			require.Greater(t, len(out), maxLen, "maxEntries %d, maxLen %d kept only %d", maxEntries, maxLen, len(kept))
		}
	}
}
