package tests

import (
	"slices"
	"testing"
	"time"

	at "github.com/VictoriaMetrics/VictoriaTraces/apptest"
	otelpb "github.com/VictoriaMetrics/VictoriaTraces/lib/protoparser/opentelemetry/pb"
)

// TestSingleTempoSearchSpansetAnd verifies that `{...} && {...}` in the Tempo search API returns traces
// where the spansets match different spans.
//
// See https://github.com/VictoriaMetrics/VictoriaTraces/issues/324
func TestSingleTempoSearchSpansetAnd(t *testing.T) {
	tc := at.NewTestCase(t)
	defer tc.Stop()

	sut := tc.MustStartVtsingle("vtsingle", []string{
		"-storageDataPath=" + tc.Dir() + "/vtsingle",
		"-retentionPeriod=100y",
	})

	const (
		traceSiblings = "000000000000000000000000000000c1"
		traceDistant  = "000000000000000000000000000000c2"
		traceSameSpan = "000000000000000000000000000000c3"
		traceOnlyA    = "000000000000000000000000000000c4"
		traceOnlyB    = "000000000000000000000000000000c5"
	)

	serviceName := "testSpansetAndService"
	endTime := time.Now()
	startTime := endTime.Add(-2 * time.Hour)
	spanTime := endTime.Add(-time.Hour)

	newSpan := func(traceID, spanID, parentSpanID string, ts time.Time, attrs ...string) *otelpb.Span {
		span := &otelpb.Span{
			TraceID:           traceID,
			SpanID:            spanID,
			ParentSpanID:      parentSpanID,
			Name:              "testSpansetAndSpan",
			StartTimeUnixNano: uint64(ts.UnixNano()),
			EndTimeUnixNano:   uint64(ts.Add(time.Millisecond).UnixNano()),
		}
		for i := 0; i < len(attrs); i += 2 {
			span.Attributes = append(span.Attributes, &otelpb.KeyValue{Key: attrs[i], Value: &otelpb.AnyValue{StringValue: &attrs[i+1]}})
		}
		return span
	}

	req := &otelpb.ExportTraceServiceRequest{
		ResourceSpans: []*otelpb.ResourceSpans{
			{
				Resource: otelpb.Resource{
					Attributes: []*otelpb.KeyValue{
						{Key: "service.name", Value: &otelpb.AnyValue{StringValue: &serviceName}},
					},
				},
				ScopeSpans: []*otelpb.ScopeSpans{
					{
						Spans: []*otelpb.Span{
							newSpan(traceSiblings, "00000000000000c1", "", spanTime, "a", "x"),
							newSpan(traceSiblings, "00000000000000c2", "00000000000000c1", spanTime, "b", "y"),
							// the distance between spans exceeds the default -search.traceMaxDurationWindow
							newSpan(traceDistant, "00000000000000c3", "", spanTime, "a", "x"),
							newSpan(traceDistant, "00000000000000c4", "00000000000000c3", spanTime.Add(30*time.Minute), "b", "y"),
							newSpan(traceSameSpan, "00000000000000c5", "", spanTime, "a", "x", "b", "y"),
							newSpan(traceOnlyA, "00000000000000c6", "", spanTime, "a", "x"),
							newSpan(traceOnlyB, "00000000000000c7", "", spanTime, "b", "y"),
						},
					},
				},
			},
		},
	}
	sut.OTLPHTTPExportTraces(t, req, at.QueryOpts{})
	sut.ForceFlush(t)

	f := func(q string, want ...string) {
		t.Helper()
		tc.Assert(&at.AssertOptions{
			Msg: "unexpected traces from /select/tempo/api/search for " + q,
			Got: func() any {
				var traceIDs []string
				for _, trace := range sut.TempoAPISearch(t, q, startTime, endTime).Traces {
					traceIDs = append(traceIDs, trace.TraceID)
				}
				slices.Sort(traceIDs)
				return traceIDs
			},
			Want: want,
		})
	}

	f(`{ span.a = "x" }`, traceSiblings, traceDistant, traceSameSpan, traceOnlyA)
	f(`{ span.b = "y" }`, traceSiblings, traceDistant, traceSameSpan, traceOnlyB)
	f(`{ span.a = "x" && span.b = "y" }`, traceSameSpan)
	f(`{ span.a = "x" } && { span.b = "y" }`, traceSiblings, traceDistant, traceSameSpan)
	f(`({ span.a = "x" } && { span.b = "y" }) || { span.c = "z" }`, traceSiblings, traceDistant, traceSameSpan)
	f(`{ span.a = "x" } && { span.c = "z" }`)
}
