package prometheus

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/giantswarm/mcp-toolkit/tooldesc"

	tooldescmcpgo "github.com/giantswarm/mcp-toolkit/tooldesc/mcpgo"
	"github.com/giantswarm/mcp-toolkit/tooldesc/tooldesctest"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"

	"github.com/giantswarm/mcp-prometheus/internal/server"
)

// toolsDocHeader heads the generated docs/tools.md; its last line heads the
// tool table that the generator puts after it.
var toolsDocHeader = "# Tools\n\nGenerated from the registered tools by `TestToolsDocIsCurrent`; " +
	"regenerate with `make tools-doc`.\n\n" + structuredContentDoc + "\n\n## Tool list"

// structuredContentDoc documents what the output schemas cannot say.
var structuredContentDoc = "## Structured content\n\n" +
	"`execute_query`, `execute_range_query`, `list_label_names`, `list_label_values` and `find_series` " +
	"answer with text and, next to it, `structuredContent` matching the tool's output schema. " +
	"The query tools return the Prometheus API `data` object, `resultType` and `result`; " +
	"sample values are strings, so `NaN`, `+Inf` and `-Inf` come through, and a native histogram sample " +
	"is under `histogram` (vector) or `histograms` (matrix). " +
	"`result` keeps the backend's order, while the text sorts a matrix by its labels. " +
	"The listing tools return their list as `result`: label names, label values or label sets. " +
	"Query statistics are not part of it. Error results carry no `structuredContent`.\n\n" +
	"```jsonc\n" +
	`// execute_query
{"resultType":"vector","result":[{"metric":{"job":"a"},"value":[1700000000,"1"]}]}
// execute_range_query
{"resultType":"matrix","result":[{"metric":{"job":"a"},"values":[[1700000000,"1"],[1700000060,"NaN"]]}]}
// list_label_names, list_label_values
{"result":["a","b"]}
// find_series, with a backend warning
{"result":[{"__name__":"up","job":"a"}],"warnings":["results truncated due to limit"]}
` + "```\n\n" +
	"The backend's warnings and info annotations are in `warnings` and `infos`. " +
	"The query tools' text does not print them, so for a query a partial response, or a result cut to `limit`, " +
	"shows only there, if the backend warns about it. " +
	fmt.Sprintf("A capped answer holds at most %d of each, the last then counting the rest, ", maxNotes) +
	fmt.Sprintf("and cuts each message to %d bytes plus `...`.\n\n", maxNoteLen) +
	fmt.Sprintf("`structuredContent` is at most %d bytes of JSON, so it can be cut while the text is complete. ", MaxResultLength) +
	"Entries are complete and kept from the start, and `truncated` then gives `total` (entries the backend " +
	"returned), `omitted`, `reason` and `narrow`. An entry that does not fit ends the list: an empty `result` " +
	"with `truncated` set means the data is too large, not that there is none. " +
	"`find_series` and `list_label_values` also list no more entries than `limit` or their default allows. " +
	"The text and `structuredContent` are cut separately, so they may stop at different entries.\n\n" +
	"An answer carries its result twice, as text and as `structuredContent`, " +
	fmt.Sprintf("so with both at their cap it is about %d bytes. ", 2*MaxResultLength) +
	"`\"unlimited\": \"true\"` lifts both caps on the query tools; the second copy then also at least doubles " +
	"the server's peak memory."

// docsServer is an MCP server with every tool registered, built once.
var docsServer = sync.OnceValues(func() (*mcpserver.MCPServer, error) {
	sc, err := server.NewServerContext(context.Background(),
		server.WithPrometheusConfig(server.PrometheusConfig{URL: "http://localhost:9090"}),
		server.WithSlogLogger(discardLogger()),
	)
	if err != nil {
		return nil, err
	}
	s := mcpserver.NewMCPServer("test", "1.0.0", mcpserver.WithToolCapabilities(true))
	if err := RegisterPrometheusTools(s, sc); err != nil {
		return nil, err
	}
	return s, nil
})

func newToolServer(t *testing.T) *mcpserver.MCPServer {
	t.Helper()
	s, err := docsServer()
	if err != nil {
		t.Fatalf("build the tool server: %v", err)
	}
	return s
}

// registeredTool is the named tool as the server lists it.
func registeredTool(t *testing.T, name string) mcp.Tool {
	t.Helper()
	st := newToolServer(t).GetTool(name)
	if st == nil {
		t.Fatalf("no tool %s", name)
	}
	return st.Tool
}

func TestToolDescriptionBudgets(t *testing.T) {
	if err := tooldescmcpgo.CheckServer(newToolServer(t), tooldesc.DefaultBudget); err != nil {
		t.Error(err)
	}
}

func TestToolsDocIsCurrent(t *testing.T) {
	page, err := tooldescmcpgo.RenderServerDoc(newToolServer(t), toolsDocHeader)
	require.NoError(t, err)
	tooldesctest.AssertDocFile(t, "../../../docs/tools.md", page)
}

func TestToolAnnotationsReadOnly(t *testing.T) {
	for name, st := range newToolServer(t).ListTools() {
		a := st.Tool.Annotations
		if a.ReadOnlyHint == nil || !*a.ReadOnlyHint {
			t.Errorf("%s: readOnlyHint is not true", name)
		}
		if a.DestructiveHint == nil || *a.DestructiveHint {
			t.Errorf("%s: destructiveHint is not false", name)
		}
		if a.IdempotentHint == nil || !*a.IdempotentHint {
			t.Errorf("%s: idempotentHint is not true", name)
		}
	}
}
