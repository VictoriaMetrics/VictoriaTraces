package pb

import (
	"strconv"
	"strings"

	"github.com/cespare/xxhash/v2"
)

// internal_fields.go contains the stream names/values, field names/values that VictoriaTraces required/generated.
//
// They're NOT part of the OpenTelemetry standard.

// TraceID shard stream field.
//
// Every span carries the TraceIDShardFieldName stream field, whose value is xxhash(trace_id) % TraceIDShardCount.
// It splits the span data streams by trace ID, so a trace ID lookup only needs to scan 1/TraceIDShardCount of the streams.
const (
	TraceIDShardFieldName = "trace_id_shard"

	// TraceIDShardCount is the number of shards for the span data streams.
	// The total number of streams is roughly (service name × span name × TraceIDShardCount).
	TraceIDShardCount = uint64(1024)
)

var traceIDShardValues = func() []string {
	a := make([]string, TraceIDShardCount)
	for i := range a {
		a[i] = strconv.Itoa(i)
	}
	return a
}()

// GetTraceIDShard returns the TraceIDShardFieldName value for the given traceID.
func GetTraceIDShard(traceID string) string {
	return traceIDShardValues[xxhash.Sum64String(traceID)%TraceIDShardCount]
}

// TraceIDShardStreamFilter returns the LogsQL stream filter matching the shards of the given traceIDs,
// e.g. `{trace_id_shard in ("1","5")}`.
func TraceIDShardStreamFilter(traceIDs ...string) string {
	seen := make(map[string]struct{}, len(traceIDs))
	values := make([]string, 0, len(traceIDs))
	for _, traceID := range traceIDs {
		shard := GetTraceIDShard(traceID)
		if _, ok := seen[shard]; ok {
			continue
		}
		seen[shard] = struct{}{}
		values = append(values, strconv.Quote(shard))
	}
	return "{" + TraceIDShardFieldName + " in (" + strings.Join(values, ",") + ")}"
}

// service graph stream and fields
const (
	ServiceGraphStreamName         = "trace_service_graph_stream"
	ServiceGraphParentFieldName    = "parent"
	ServiceGraphChildFieldName     = "child"
	ServiceGraphCallCountFieldName = "callCount"
)
