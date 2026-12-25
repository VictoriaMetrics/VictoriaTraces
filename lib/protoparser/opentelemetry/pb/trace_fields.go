package pb

// trace_fields.go contains field names when storing OTLP trace span data in VictoriaLogs.

// Resource
const (
	ResourceAttrPrefix      = "resource.attribute."
	ResourceAttrServiceName = "resource.attribute.service.name" // ResourceAttrServiceName service name is a special resource attribute
)

// ScopeSpans - InstrumentationScope
const (
	InstrumentationScopeName       = "scope.name"
	InstrumentationScopeVersion    = "scope.version"
	InstrumentationScopeAttrPrefix = "scope.attribute."
)

// Span
const (
	TraceIDField                = "trace_id"
	SpanIDField                 = "span_id"
	TraceStateField             = "trace_state"
	ParentSpanIDField           = "parent_span_id"
	FlagsField                  = "flags"
	NameField                   = "name"
	KindField                   = "kind"
	StartTimeUnixNanoField      = "start_time_unix_nano"
	EndTimeUnixNanoField        = "end_time_unix_nano"
	SpanAttrPrefixField         = "span.attribute."
	DroppedAttributesCountField = "dropped_attributes_count"
	// Span_Event Here
	DroppedEventsCountField = "dropped_events_count"
	// Span_Link Here
	DroppedLinksCountField = "dropped_links_count"
	// Status Here

	// DurationField field is calculated by end-start to allow duration filter on span.
	// It's not part of OTLP.
	DurationField = "duration"

	// SpanAttrDbSystemName is a special fields used by service graph queries.
	SpanAttrDbSystemName = "span.attribute.db.system.name"
)

// Span_Event
const (
	// EventPrefix is the prefix for all span event fields.
	// Each event field name ends with IndexSeparator + the event index, e.g. "event.name.0".
	EventPrefix = "event."

	EventTimeUnixNanoField           = "time_unix_nano"
	EventNameField                   = "name"
	EventAttrPrefix                  = "attribute." // it'll be used as EventPrefix+EventAttrPrefix
	EventDroppedAttributesCountField = "dropped_attributes_count"
)

// Span_Link
const (
	LinkPrefix = "link."

	LinkTraceIDField                = "trace_id"
	LinkSpanIDField                 = "span_id"
	LinkTraceStateField             = "trace_state"
	LinkAttrPrefix                  = "attribute." // it'll be used as LinkPrefix+LinkAttrPrefix
	LinkDroppedAttributesCountField = "dropped_attributes_count"
	LinkFlagsField                  = "flags"
)

// IndexSeparator separates a span event/link field name from the index of the event/link, e.g. "link.trace_id.0".
const IndexSeparator = "."

// Status
const (
	StatusMessageField = "status.message"
	StatusCodeField    = "status.code"
)
