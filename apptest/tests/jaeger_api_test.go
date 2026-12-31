package tests

import (
	"testing"
	"time"

	"github.com/VictoriaMetrics/VictoriaMetrics/lib/fs"
	at "github.com/VictoriaMetrics/VictoriaTraces/apptest"
)

func TestSingleJaegerDurationBounds(t *testing.T) {
	fs.MustRemoveDir(t.Name())
	tc := at.NewTestCase(t)
	defer tc.Stop()
	sut := tc.MustStartDefaultVtsingle()

	req, _ := getDefaultIngestRequestAndAssertFunc(tc, sut)
	span := req.ResourceSpans[0].ScopeSpans[0].Spans[0]
	spanDuration := time.Duration(span.EndTimeUnixNano - span.StartTimeUnixNano)
	sut.OTLPHTTPExportTraces(t, req, at.QueryOpts{})
	sut.ForceFlush(t)

	assertFunc := func(msg string, durationMin, durationMax time.Duration, want []string) {
		t.Helper()
		params := at.JaegerQueryParam{}
		params.ServiceName = "testKeyIngestQueryService"
		params.DurationMin = durationMin
		params.DurationMax = durationMax
		tc.Assert(&at.AssertOptions{
			Msg: msg,
			Got: func() any {
				result := sut.JaegerAPITraces(t, params, at.QueryOpts{})
				var ids []string
				for _, trace := range result.Data {
					ids = append(ids, trace.TraceID)
				}
				return ids
			},
			Want:    want,
			Retries: 50, // A newly ingested span can take a moment to appear in search results.
		})
	}

	// Setting both bounds to the exact span duration matches the span only if both of them are inclusive.
	// This must go first: it waits until the span is searchable, so the empty results below come from the filters.
	assertFunc("minDuration and maxDuration equal to the span duration should include the span", spanDuration, spanDuration, []string{span.TraceID})

	assertFunc("minDuration above the span duration should exclude the span", spanDuration+time.Millisecond, 0, nil)
	assertFunc("maxDuration below the span duration should exclude the span", 0, spanDuration-time.Millisecond, nil)
}
