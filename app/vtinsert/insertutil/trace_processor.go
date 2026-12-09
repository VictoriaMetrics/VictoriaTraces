package insertutil

import (
	"fmt"

	"github.com/VictoriaMetrics/VictoriaLogs/lib/logstorage"
	"github.com/VictoriaMetrics/metrics"
)

// traceSpanProcessor is a wrapper logMessageProcessor.
type traceSpanProcessor struct {
	lmp *logMessageProcessor
}

// NewTraceProcessor returns new TraceSpansProcessor for the given cp.
//
// MustClose() must be called on the returned TraceSpansProcessor when it is no longer needed.
func (cp *CommonParams) NewTraceProcessor(protocolName string, isStreamMode bool) LogMessageProcessor {
	lr := logstorage.GetLogRows(cp.StreamFields, cp.IgnoreFields, cp.DecolorizeFields, cp.ExtraFields, *DefaultMsgValue)
	rowsIngestedTotal := metrics.GetOrCreateCounter(fmt.Sprintf("vt_rows_ingested_total{type=%q}", protocolName))
	bytesIngestedTotal := metrics.GetOrCreateCounter(fmt.Sprintf("vt_bytes_ingested_total{type=%q}", protocolName))
	flushDuration := metrics.GetOrCreateSummary(fmt.Sprintf("vt_insert_flush_duration_seconds{type=%q}", protocolName))
	tsp := &traceSpanProcessor{
		lmp: &logMessageProcessor{
			cp: cp,
			lr: lr,

			rowsIngestedTotal:  rowsIngestedTotal,
			bytesIngestedTotal: bytesIngestedTotal,
			flushDuration:      flushDuration,

			stopCh: make(chan struct{}),
		},
	}

	if isStreamMode {
		tsp.lmp.initPeriodicFlush()
	}

	messageProcessorCount.Add(1)
	return tsp
}

// AddRow adds new log message to lmp with the given timestamp and fields.
//
// If streamFieldsLen >= 0, then the given number of initial fields is used as log stream fields instead of the pre-configured stream fields.
func (tsp *traceSpanProcessor) AddRow(timestamp int64, fields []logstorage.Field, streamFieldsLen int) {
	tsp.lmp.AddRow(timestamp, fields, streamFieldsLen)
}

// MustClose flushes the remaining data and releases resources.
func (tsp *traceSpanProcessor) MustClose() {
	tsp.lmp.MustClose()
}

// AddInsertRow is a wrapper function of logMessageProcessor.AddInsertRow.
// It's called from `internalinsert` with rows whose stream tags were already built by vtinsert.
func (tsp *traceSpanProcessor) AddInsertRow(r *logstorage.InsertRow) {
	tsp.lmp.AddInsertRow(r)
}
