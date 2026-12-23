package prometheus

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/prometheus/common/model"
)

// structuredData is the structuredContent of the query and listing tools: the
// Prometheus API data object for a query, and for a listing, whose data is a
// bare array, that array under the same "result" key.
type structuredData struct {
	ResultType string      `json:"resultType,omitempty"`
	Result     any         `json:"result"`
	Truncated  *truncation `json:"truncated,omitempty"`
	Warnings   []string    `json:"warnings,omitempty"`
	Infos      []string    `json:"infos,omitempty"`
}

// Bounds on the warnings and infos of a capped answer. Even with every byte
// escaped they leave room for entries under MaxResultLength.
const (
	maxNotes   = 10
	maxNoteLen = 300
)

// boundNotes keeps the first maxNotes warnings or infos, each cut to
// maxNoteLen bytes, and says what it cut.
func boundNotes(notes []string) []string {
	bounded := make([]string, 0, min(len(notes), maxNotes))
	for i, note := range notes {
		if i == maxNotes-1 && len(notes) > maxNotes {
			return append(bounded, fmt.Sprintf("... and %d more", len(notes)-i))
		}
		if len(note) > maxNoteLen {
			note = strings.ToValidUTF8(note[:maxNoteLen], "") + "..."
		}
		bounded = append(bounded, note)
	}
	return bounded
}

const (
	queryNarrowing = `Narrow with label matchers, aggregation or topk(), a shorter time range or a larger step, ` +
		`or pass "unlimited": "true".`
	listingNarrowing = `Narrow with "matches" or the time window; "limit" sets how many entries are listed, ` +
		`within the size cap.`
)

// Output schemas of the query and listing tools.
const (
	truncatedSchema = `"truncated":{"type":"object","description":"Set when entries were left out of result",` +
		`"properties":{"total":{"type":"integer"},"omitted":{"type":"integer"},"reason":{"type":"string"},"narrow":{"type":"string"}},` +
		`"required":["total","omitted","reason","narrow"]}`

	// commonSchema holds the properties every tool's structuredContent may have.
	commonSchema = truncatedSchema + `,"warnings":{"type":"array","items":{"type":"string"}},` +
		`"infos":{"type":"array","items":{"type":"string"}}`

	queryOutputSchema = `{"type":"object","properties":{` +
		`"resultType":{"type":"string","enum":["vector","matrix","scalar"]},` +
		`"result":{"type":"array","description":"Prometheus API result: series for vector and matrix, [time, value] for scalar; sample values are strings"},` +
		commonSchema + `},"required":["resultType","result"]}`

	stringListOutputSchema = `{"type":"object","properties":{"result":{"type":"array","items":{"type":"string"}},` +
		commonSchema + `},"required":["result"]}`

	seriesOutputSchema = `{"type":"object","properties":{"result":{"type":"array","description":"Label sets",` +
		`"items":{"type":"object","additionalProperties":{"type":"string"}}},` +
		commonSchema + `},"required":["result"]}`
)

func withOutputSchema(schema string) mcp.ToolOption {
	return mcp.WithRawOutputSchema(json.RawMessage(schema))
}

// queryData is the structured form of a query result, cut to maxLen bytes of
// JSON (0 for no cap).
func queryData(result *QueryResult, maxLen int) (structuredData, error) {
	data := structuredData{ResultType: result.ResultType, Warnings: result.Warnings, Infos: result.Infos}
	if maxLen > 0 {
		data.Warnings, data.Infos = boundNotes(data.Warnings), boundNotes(data.Infos)
	}

	switch v := result.Result.(type) {
	case model.Vector:
		return cappedData(data, v, 0, "", maxLen, queryNarrowing)
	case model.Matrix:
		return cappedData(data, v, 0, "", maxLen, queryNarrowing)
	}

	// What is left is a scalar, one [time, value] pair: nothing to cut. A
	// string result is an error before this, client_golang does not decode it.
	data.Result = result.Result
	return data, nil
}

func sizeReason(maxLen int) string {
	return fmt.Sprintf("result over %d bytes", maxLen)
}

// cappedData puts into data.Result as many complete entries, in order, as
// maxEntries and maxLen bytes of the encoded data allow (0 for no bound), and
// marks what it left out; reason says why maxEntries did.
func cappedData[E any](data structuredData, entries []E, maxEntries int, reason string, maxLen int, narrow string) (structuredData, error) {
	total := len(entries)
	n := total
	if maxEntries > 0 && maxEntries < n {
		n = maxEntries
	}

	// The bytes around the entries, with and without the truncated marker.
	data.Result = []json.RawMessage{}
	bare, err := json.Marshal(data)
	if err != nil {
		return data, err
	}
	data.Truncated = &truncation{Total: total, Omitted: total, Reason: sizeReason(maxLen), Narrow: narrow}
	marked, err := json.Marshal(data)
	if err != nil {
		return data, err
	}

	// size is that of the entries and their commas; fits counts those that
	// still leave room for the marker.
	raw := []json.RawMessage{}
	size, fits, overflow := 0, 0, false
	for _, entry := range entries[:n] {
		b, err := json.Marshal(entry)
		if err != nil {
			return data, err
		}
		if len(raw) > 0 {
			size++
		}
		size += len(b)
		if maxLen > 0 && len(bare)+size > maxLen {
			overflow = true
			break
		}
		raw = append(raw, b)
		if len(marked)+size <= maxLen {
			fits = len(raw)
		}
	}
	// A cut answer also has to hold the marker.
	if maxLen > 0 && (overflow || (n < total && len(marked)+size > maxLen)) {
		raw, reason = raw[:fits], sizeReason(maxLen)
	}

	data.Result, data.Truncated = raw, nil
	if omitted := total - len(raw); omitted > 0 {
		data.Truncated = &truncation{Total: total, Omitted: omitted, Reason: reason, Narrow: narrow}
	}
	return data, nil
}
