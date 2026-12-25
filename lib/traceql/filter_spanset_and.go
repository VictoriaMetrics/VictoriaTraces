package traceql

import (
	"strings"

	otelpb "github.com/VictoriaMetrics/VictoriaTraces/lib/protoparser/opentelemetry/pb"
)

// filterSpansetAnd contains spansets joined by && operator, e.g. `{...} && {...}`.
//
// Unlike filterAnd, which must be satisfied by a single span, it matches traces where every spanset
// has at least one matching span, and selects the spans matching any of the spansets in these traces.
type filterSpansetAnd struct {
	filters []filter
}

// String returns `(s1 or ... or sN) and trace_id:in(s1) and ... and trace_id:in(sN)` in LogsQL.
//
// Spansets without span-level conditions such as `{}` are skipped, since they match every trace.
//
// Nested spansets are put into the `(s1 or ... or sN)` part without their trace_id:in(...) filters.
// Otherwise the length of the result grows exponentially with the nesting depth.
func (fs *filterSpansetAnd) String() string {
	var spansets []string
	for _, f := range fs.filters {
		if s := f.String(); s != "*" {
			spansets = append(spansets, s)
		}
	}
	if len(spansets) == 0 {
		return "*"
	}
	if len(spansets) == 1 {
		return spansets[0]
	}

	var sb strings.Builder
	sb.WriteString(dropTraceConditions(fs).String())
	for _, s := range spansets {
		sb.WriteString(" and " + otelpb.TraceIDField + `:in({` + quoteFieldNameIfNeeded(otelpb.ResourceAttrServiceName) + `!=""} and ` + s + ` | fields ` + otelpb.TraceIDField + `)`)
	}
	return sb.String()
}

func (fs *filterSpansetAnd) GetTraceDurationFilters() []*filterCommon {
	var result []*filterCommon
	for _, f := range fs.filters {
		result = append(result, f.GetTraceDurationFilters()...)
	}
	return result
}

// isSpansetFilter returns true if f consists only of spansets (`{...}`) instead of conditions on a single span.
func isSpansetFilter(f filter) bool {
	switch t := f.(type) {
	case *filterTrace, *filterSpansetAnd:
		return true
	case *filterOr:
		for _, f := range t.filters {
			if !isSpansetFilter(f) {
				return false
			}
		}
		return len(t.filters) > 0
	}
	return false
}

// dropTraceConditions replaces every `{...} && {...}` at f with `{...} || {...}`.
//
// The returned filter selects the needed spans from traces, which are already known to match f.
func dropTraceConditions(f filter) filter {
	var filters []filter
	switch t := f.(type) {
	case *filterSpansetAnd:
		for _, f := range t.filters {
			f = dropTraceConditions(f)
			// filterOr is never converted to `*`, so do not spend time on converting it to string at every nesting level.
			if _, ok := f.(*filterOr); ok || f.String() != "*" {
				filters = append(filters, f)
			}
		}
		if len(filters) == 0 {
			return &filterNoop{}
		}
	case *filterOr:
		for _, f := range t.filters {
			filters = append(filters, dropTraceConditions(f))
		}
	default:
		return f
	}
	if len(filters) == 1 {
		return filters[0]
	}
	return &filterOr{
		filters: filters,
	}
}
