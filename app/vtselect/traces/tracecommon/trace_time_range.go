package tracecommon

import (
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/VictoriaMetrics/VictoriaLogs/lib/logstorage"

	otelpb "github.com/VictoriaMetrics/VictoriaTraces/lib/protoparser/opentelemetry/pb"
)

const (
	traceTimeRangeMinTimeField   = "min_time"
	traceTimeRangeMaxTimeField   = "max_time"
	traceTimeRangeStartTimeField = "trace_start_time"
	traceTimeRangeEndTimeField   = "trace_end_time"
)

// TraceTimeRangeQuery returns the LogsQL query that finds the time range of the given traceID
// in the span data streams sharded by trace_id_shard.
//
// query: {trace_id_shard="xx"} AND trace_id:=traceID | stats min(_time), max(_time), min(start_time_unix_nano), max(end_time_unix_nano)
func TraceTimeRangeQuery(traceID string) string {
	return fmt.Sprintf(
		`%s AND %s:=%q | stats min(_time) %s, max(_time) %s, min(%s) %s, max(%s) %s`,
		otelpb.TraceIDShardStreamFilter(traceID),
		otelpb.TraceIDField, traceID,
		traceTimeRangeMinTimeField,
		traceTimeRangeMaxTimeField,
		otelpb.StartTimeUnixNanoField, traceTimeRangeStartTimeField,
		otelpb.EndTimeUnixNanoField, traceTimeRangeEndTimeField,
	)
}

// TraceTimeRange collects the result of the TraceTimeRangeQuery.
type TraceTimeRange struct {
	mu        sync.Mutex
	found     bool
	minTimeNs int64
	maxTimeNs int64
}

// WriteBlock is the callback for the TraceTimeRangeQuery result. It is safe to call it concurrently.
func (tr *TraceTimeRange) WriteBlock(_ uint, db *logstorage.DataBlock) {
	if db.RowsCount() == 0 {
		return
	}

	tr.mu.Lock()
	defer tr.mu.Unlock()

	for _, c := range db.GetColumns(false) {
		for _, v := range c.Values {
			if v == "" {
				continue
			}
			var ns int64
			var ok bool
			switch c.Name {
			case traceTimeRangeMinTimeField, traceTimeRangeMaxTimeField:
				ns, ok = logstorage.TryParseTimestampRFC3339Nano(v)
			case traceTimeRangeStartTimeField, traceTimeRangeEndTimeField:
				n, err := strconv.ParseInt(v, 10, 64)
				ns, ok = n, err == nil && n > 0
			}
			if !ok {
				continue
			}
			if !tr.found {
				tr.found = true
				tr.minTimeNs, tr.maxTimeNs = ns, ns
				continue
			}
			tr.minTimeNs = min(tr.minTimeNs, ns)
			tr.maxTimeNs = max(tr.maxTimeNs, ns)
		}
	}
}

// Found returns true if the trace has been found.
func (tr *TraceTimeRange) Found() bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.found
}

// Result returns the time range of the trace, extended by -search.traceMaxDurationWindow on both sides.
//
// The extension is needed because the trace may be split across the boundary of the searched time window,
// so the spans outside the window were not seen by the TraceTimeRangeQuery.
func (tr *TraceTimeRange) Result() (time.Time, time.Time) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return time.Unix(0, tr.minTimeNs).Add(-*TraceMaxDurationWindow), time.Unix(0, tr.maxTimeNs).Add(*TraceMaxDurationWindow)
}
