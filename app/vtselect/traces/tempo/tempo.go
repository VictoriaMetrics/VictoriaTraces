package tempo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/valyala/bytebufferpool"

	"github.com/VictoriaMetrics/VictoriaLogs/lib/logstorage"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/httpserver"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/logger"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/timeutil"
	"github.com/VictoriaMetrics/metrics"

	"github.com/VictoriaMetrics/VictoriaTraces/app/vtselect/traces/tracecommon"
	"github.com/VictoriaMetrics/VictoriaTraces/app/vtstorage"
	otelpb "github.com/VictoriaMetrics/VictoriaTraces/lib/protoparser/opentelemetry/pb"
	"github.com/VictoriaMetrics/VictoriaTraces/lib/traceql"
)

var (
	tempoSearchTagsRequests = metrics.NewCounter(`vt_http_requests_total{path="/select/tempo/api/v2/search/tags"}`)
	tempoSearchTagsDuration = metrics.NewSummary(`vt_http_request_duration_seconds{path="/select/tempo/api/v2/search/tags"}`)

	tempoSearchTagValuesRequests = metrics.NewCounter(`vt_http_requests_total{path="/select/tempo/api/v2/search/tag/*/values"}`)
	tempoSearchTagValuesDuration = metrics.NewSummary(`vt_http_request_duration_seconds{path="/select/tempo/api/v2/search/tag/*/values"}`)

	tempoSearchRequests = metrics.NewCounter(`vt_http_requests_total{path="/select/tempo/api/search"}`)
	tempoSearchDuration = metrics.NewSummary(`vt_http_request_duration_seconds{path="/select/tempo/api/search"}`)

	tempoQueryRequests = metrics.NewCounter(`vt_http_requests_total{path="/select/tempo/api/traces/*"}`)
	tempoQueryDuration = metrics.NewSummary(`vt_http_request_duration_seconds{path="/select/tempo/api/traces/*"}`)

	tempoQueryV2Requests = metrics.NewCounter(`vt_http_requests_total{path="/select/tempo/api/v2/traces/*"}`)
	tempoQueryV2Duration = metrics.NewSummary(`vt_http_request_duration_seconds{path="/select/tempo/api/v2/traces/*"}`)

	tempoMetricsQueryRangeRequests = metrics.NewCounter(`vt_http_requests_total{path="/select/tempo/api/metrics/query_range"}`)
	tempoMetricsQueryRangeDuration = metrics.NewSummary(`vt_http_request_duration_seconds{path="/select/tempo/api/metrics/query_range"}`)
)

var (
	defaultNoopFilter, _ = traceql.ParseQuery("{}")
)

func RequestHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) bool {
	httpserver.EnableCORS(w, r)
	startTime := time.Now()
	path := r.URL.Path
	if path == "/select/tempo/api/echo" {
		// mainly for datasource creation health check.
		_, _ = w.Write([]byte("echo"))
		return true
	} else if path == "/select/tempo/api/v2/search/tags" {
		tempoSearchTagsRequests.Inc()
		processSearchTagsRequest(ctx, w, r)
		tempoSearchTagsDuration.UpdateDuration(startTime)
		return true
	} else if strings.HasPrefix(path, "/select/tempo/api/v2/search/tag/") && strings.HasSuffix(path, "/values") {
		tempoSearchTagValuesRequests.Inc()
		processSearchTagValuesRequest(ctx, w, r)
		tempoSearchTagValuesDuration.UpdateDuration(startTime)
		return true
	} else if path == "/select/tempo/api/search" {
		tempoSearchRequests.Inc()
		processSearchRequest(ctx, w, r)
		tempoSearchDuration.UpdateDuration(startTime)
		return true
	} else if path == "/select/tempo/api/metrics/query_range" {
		tempoMetricsQueryRangeRequests.Inc()
		processMetricsQueryRangeRequest(ctx, w, r)
		tempoMetricsQueryRangeDuration.UpdateDuration(startTime)
		return true
	} else if strings.HasPrefix(path, "/select/tempo/api/traces/") && len(path) > len("/select/tempo/api/traces/") {
		tempoQueryRequests.Inc()
		processQueryRequest(ctx, w, r)
		tempoQueryDuration.UpdateDuration(startTime)
		return true
	} else if path == "/select/tempo/api/v2/traces/diff" {
		http.Error(w, "trace diff support is unavailable as this feature is experimental", http.StatusNotFound)
		return true
	} else if strings.HasPrefix(path, "/select/tempo/api/v2/traces/") && len(path) > len("/select/tempo/api/v2/traces/") {
		tempoQueryV2Requests.Inc()
		processQueryV2Request(ctx, w, r)
		tempoQueryV2Duration.UpdateDuration(startTime)
		return true
	}
	return false
}

// processSearchTagsRequest handle the Tempo /api/v2/search/tags API request.
func processSearchTagsRequest(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	cp, err := tracecommon.GetCommonParams(r)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	params, err := parseTempoAPIParam(ctx, r, true, *tracecommon.TraceMaxTags)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	q := r.URL.Query()
	scope := q.Get("scope")

	result, err := searchTags(ctx, cp, params.q, scope, params.start.UnixNano(), params.end.UnixNano(), params.limit)
	if err != nil {
		httpserver.Errorf(w, r, "cannot get services list: %s", err)
		return
	}

	// Write results
	w.Header().Set("Content-Type", "application/json")
	WriteSearchTagsResponse(w, result.resourceTagList, result.spanTagList, result.eventTagList, result.linkTagList, result.instrumentationScopeTagList, result.intrinsicTagList)
}

// processSearchTagValuesRequest handle the Tempo /api/v2/search/tag/*/values API request.
func processSearchTagValuesRequest(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	cp, err := tracecommon.GetCommonParams(r)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	// extract the `tag` name.
	// the path must be like `/select/tempo/api/v2/search/tag/<tag>/values`.
	u := r.URL.Path[len("/select/tempo/api/v2/search/tag/"):]

	// check for invalid path: /select/tempo/api/v2/search/tag/values
	if !strings.Contains(u, "/") {
		httpserver.Errorf(w, r, "incorrect query path [%s]", r.URL.Path)
		return
	}
	tagName := u[:len(u)-len("/values")]
	if len(tagName) == 0 {
		httpserver.Errorf(w, r, "incorrect query path [%s]", r.URL.Path)
		return
	}

	params, err := parseTempoAPIParam(ctx, r, true, *tracecommon.TraceMaxTags)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	// let's start from basic fields: service name, span name and status first.
	var mappedTagName string
	switch tagName {
	case "service.name", ".service.name": // it's not documented why a `.` could be the prefix. for compatible, add this special case for now.
		mappedTagName = otelpb.ResourceAttrServiceName
	case "status":
		mappedTagName = otelpb.StatusCodeField
	case "name", ".name":
		mappedTagName = otelpb.NameField
	default:
		if strings.HasPrefix(tagName, "resource.") {
			mappedTagName = otelpb.ResourceAttrPrefix + tagName[len("resource."):]
		} else if strings.HasPrefix(tagName, "span.") {
			mappedTagName = otelpb.SpanAttrPrefixField + tagName[len("span."):]
		} else if strings.HasPrefix(tagName, "event.") {
			mappedTagName = otelpb.EventPrefix + otelpb.EventAttrPrefix + tagName[len("event."):]
		} else {
			mappedTagName = tagName
		}
	}

	result, err := searchTagValues(ctx, cp, params.q, mappedTagName, params.start.UnixNano(), params.end.UnixNano(), params.limit)
	if err != nil {
		httpserver.Errorf(w, r, "cannot get tag values: %s", err)
		return
	}

	// Write results
	w.Header().Set("Content-Type", "application/json")
	WriteSearchTagValuesResponse(w, result)
}

// processSearchRequest handle the Tempo /api/v1/search API request.
func processSearchRequest(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	cp, err := tracecommon.GetCommonParams(r)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	params, err := parseTempoAPIParam(ctx, r, true, *tracecommon.TraceMaxTraces)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	spss := 3
	spssStr := r.URL.Query().Get("spss")
	if spssStr != "" {
		spss, err = strconv.Atoi(spssStr)
		if err != nil {
			httpserver.Errorf(w, r, "incorrect spss param:%s , %s", spssStr, err)
			return
		}
	}

	result, err := searchTraces(ctx, cp, params.q, params.start, params.end, params.limit, spss)
	if err != nil {
		httpserver.Errorf(w, r, "cannot get traces list: %s", err)
		return
	}

	// Write results
	w.Header().Set("Content-Type", "application/json")
	WriteSearchResponse(w, result)
}

// getTraceByID fetches the trace whose ID follows pathPrefix in the request path and
// converts it into resource spans. It is shared by the v1 (/api/traces/<id>) and
// v2 (/api/v2/traces/<id>) trace-by-ID APIs, which differ only in the response wrapper.
//
// On error it writes the HTTP error response and returns ok=false.
func getTraceByID(ctx context.Context, cp *tracecommon.CommonParams, traceID string, start, end time.Time) ([]*otelpb.ResourceSpans, error) {
	rows, err := GetTrace(ctx, cp, traceID, start, end)
	if err != nil {
		return nil, fmt.Errorf("cannot get traces list: %s", err)
	}

	resourceSpans, err := rowsToResourceSpans(rows)
	if err != nil {
		return nil, fmt.Errorf("cannot parse rows into resource spans: %s", err)
	}

	return resourceSpans, nil
}

// processQueryRequest handle the Tempo /api/traces/<traceid> (v1) API request.
//
// The v1 API returns the bare Trace message, unlike the v2 API which wraps it in a
// TraceByIDResponse.
func processQueryRequest(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	cp, err := tracecommon.GetCommonParams(r)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	params, err := parseTempoAPIParam(ctx, r, false, *tracecommon.TraceMaxTraces)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	traceID := r.URL.Path[len("/select/tempo/api/traces/"):]
	if len(traceID) == 0 {
		httpserver.Errorf(w, r, "incorrect query path [%s]", r.URL.Path)
		return
	}

	resourceSpans, err := getTraceByID(ctx, cp, traceID, params.start, params.end)
	if err != nil {
		httpserver.Errorf(w, r, "cannot get traces list: %s", err)
		return
	}

	if r.Header.Get("Accept") == "application/protobuf" {
		writeTraceByIDV1Proto(w, resourceSpans)
	} else {
		// default JSON
		w.Header().Set("Content-Type", "application/json")
		WriteTraceByIDV1JSON(w, resourceSpans)
	}
}

// writeTraceByIDV1Proto marshals TempoTrace and writes it as a protobuf HTTP response.
func writeTraceByIDV1Proto(w http.ResponseWriter, resourceSpans []*otelpb.ResourceSpans) {
	resp := otelpb.TempoTrace{
		ResourceSpan: resourceSpans,
	}

	b := bytebufferpool.Get()
	defer bytebufferpool.Put(b)

	b.B = resp.MarshalProtobuf(b.B)

	w.Header().Set("Content-Type", "application/protobuf")
	w.Header().Set("Content-Length", strconv.Itoa(b.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.Bytes())
}

// processQueryV2Request handle the Tempo /api/v2/traces/<traceid> API request.
func processQueryV2Request(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	cp, err := tracecommon.GetCommonParams(r)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	params, err := parseTempoAPIParam(ctx, r, false, *tracecommon.TraceMaxTraces)
	if err != nil {
		httpserver.Errorf(w, r, "incorrect query params: %s", err)
		return
	}

	traceID := r.URL.Path[len("/select/tempo/api/v2/traces/"):]
	if len(traceID) == 0 {
		httpserver.Errorf(w, r, "incorrect query path [%s]", r.URL.Path)
		return
	}

	resourceSpans, err := getTraceByID(ctx, cp, traceID, params.start, params.end)
	if err != nil {
		httpserver.Errorf(w, r, "cannot get traces by id: %s", err)
		return
	}

	if r.Header.Get("Accept") == "application/protobuf" {
		writeTraceByIDV2Proto(w, resourceSpans)
	} else {
		// default JSON
		w.Header().Set("Content-Type", "application/json")
		WriteTraceByIDV2JSON(w, resourceSpans)
	}
}

// writeTraceByIDV2Proto marshals TempoTraceByIDResponse and writes it as a protobuf HTTP response.
func writeTraceByIDV2Proto(w http.ResponseWriter, resourceSpans []*otelpb.ResourceSpans) {
	resp := otelpb.TempoTraceByIDResponse{
		Trace: otelpb.TempoTrace{
			ResourceSpan: resourceSpans,
		},
	}

	b := bytebufferpool.Get()
	defer bytebufferpool.Put(b)

	b.B = resp.MarshalProtobuf(b.B)

	w.Header().Set("Content-Type", "application/protobuf")
	w.Header().Set("Content-Length", strconv.Itoa(b.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.Bytes())
}

type searchTagResult struct {
	resourceTagList, spanTagList, eventTagList, linkTagList, instrumentationScopeTagList, intrinsicTagList []string
}

// intrinsicTags is the static set of intrinsic span attributes advertised under
// the "intrinsic" scope of /api/v2/search/tags, matching Tempo. Intrinsics have
// no attribute prefix (unlike resource_attr:/span_attr:) so they are not
// discovered by the field_names scan; without this list they never appear in
// Grafana Traces Drilldown's attribute breakdown. Only intrinsics that
// VictoriaTraces can filter and group by are listed, so every advertised tag
// works in the breakdown:
//   - name     -> NameField
//   - kind     -> KindField
//   - status   -> StatusCodeField (see TraceQLFieldToVTField)
//   - duration -> DurationField
var intrinsicTags = []string{
	otelpb.NameField,
	otelpb.KindField,
	"status",
	otelpb.DurationField,
}

func getIntrinsicTagsCopy() []string {
	c := make([]string, len(intrinsicTags))
	copy(c, intrinsicTags)
	return c
}

func searchTags(ctx context.Context, cp *tracecommon.CommonParams, traceQLStr string, scope string, start, end int64, limit int) (*searchTagResult, error) {
	// transform traceQL into LogsQL as filter. It should contain filter only without any pipe.
	filterQuery, err := traceql.ParseQuery(traceQLStr)
	if err != nil {
		filterQuery = defaultNoopFilter
	}

	// exclude queries that contain non-hint pipes (select/by/with are OK to ignore).
	if filterQuery.HasNonHintPipe() {
		return nil, fmt.Errorf("cannot use query pipes in search tag values API: %s", traceQLStr)
	}
	filterQuery.StripHintPipes()

	scopes := ``
	pipeLimit := limit
	switch scope {
	case "instrumentation":
		scopes = fmt.Sprintf(`| filter name:"%s:"*`, otelpb.InstrumentationScopeAttrPrefix)
	case "resource":
		scopes = fmt.Sprintf(`| filter name:"%s:"*`, otelpb.ResourceAttrPrefix)
	case "span":
		scopes = fmt.Sprintf(`| filter name:"%s:"*`, otelpb.SpanAttrPrefixField)
	case "event":
		//scopes = fmt.Sprintf(`| filter name:"%s:"*`, otelpb.EventPrefix+otelpb.EventAttrPrefix)
		return nil, errors.New("scope: event is not supported yet")
	case "link":
		return nil, errors.New("scope: link is not supported yet")
		//scopes = fmt.Sprintf(`| filter name:"%s:"*`, otelpb.LinkPrefix+otelpb.LinkAttrPrefix)
	case "intrinsic":
		// Intrinsics are a fixed set independent of ingested data, so there is no
		// need to scan field names — return the static list directly.
		return &searchTagResult{
			resourceTagList:             []string{},
			spanTagList:                 []string{},
			instrumentationScopeTagList: []string{},
			eventTagList:                []string{},
			linkTagList:                 []string{},
			intrinsicTagList:            getIntrinsicTagsCopy(),
		}, nil
	case "", "all":
		// todo: this does not align with the doc, but user usually don't expect a result fully match the limit
		// because they're not really looking for a specific tag name when no scope argument is used. it's likely
		// to be an initial request when loading possible option on the search page.
		// so returning "something" should be enough.
		pipeLimit = limit * 3
	default:
		return nil, fmt.Errorf("unsupported scope: %s", scope)
	}

	qStr := fmt.Sprintf(`%s | field_names %s | uniq by (name)`,
		filterQuery.String(), scopes,
	)

	q, err := logstorage.ParseQueryAtTimestamp(qStr, time.Now().UnixNano())
	if err != nil {
		return nil, fmt.Errorf("cannot parse query [%s]: %s", qStr, err)
	}
	q.AddTimeFilter(start, end)
	q.AddPipeOffsetLimit(0, uint64(pipeLimit))

	fieldNames, err := singleFieldQueryHelper(ctx, q, cp, pipeLimit)
	if err != nil {
		return nil, fmt.Errorf("cannot parse query [%s]: %s", qStr, err)
	}

	result := &searchTagResult{
		resourceTagList:             []string{},
		spanTagList:                 []string{},
		instrumentationScopeTagList: []string{},
		eventTagList:                []string{},
		linkTagList:                 []string{},
		intrinsicTagList:            []string{},
	}
	// scope=all / empty scope: advertise intrinsics alongside the discovered
	// attribute tags so the Drilldown breakdown lists name/kind/status/duration.
	if scope == "" || scope == "all" {
		result.intrinsicTagList = getIntrinsicTagsCopy()
	}
	for i := range fieldNames {
		if strings.HasPrefix(fieldNames[i], otelpb.SpanAttrPrefixField) {
			result.spanTagList = appendNoExceedN(result.spanTagList, fieldNames[i][len(otelpb.SpanAttrPrefixField):], int64(limit))
		} else if strings.HasPrefix(fieldNames[i], otelpb.ResourceAttrPrefix) {
			result.resourceTagList = appendNoExceedN(result.resourceTagList, fieldNames[i][len(otelpb.ResourceAttrPrefix):], int64(limit))
		} else if strings.HasPrefix(fieldNames[i], otelpb.InstrumentationScopeAttrPrefix) {
			result.instrumentationScopeTagList = appendNoExceedN(result.instrumentationScopeTagList, fieldNames[i][len(otelpb.InstrumentationScopeAttrPrefix):], int64(limit))
		} else {
			// strings.HasPrefix(fieldNames[i], otelpb.LinkPrefix+otelpb.LinkAttrPrefix) || strings.HasPrefix(fieldNames[i], otelpb.EventPrefix+otelpb.EventAttrPrefix)
			//lIdx := strings.LastIndex(fieldNames[i], ":")
			//result.linkTagList = appendNoExceedN(result.linkTagList, fieldNames[i][len(otelpb.LinkPrefix+otelpb.LinkAttrPrefix):lIdx], limit)

			//lIdx := strings.LastIndex(fieldNames[i], ":")
			//result.eventTagList = appendNoExceedN(result.eventTagList, fieldNames[i][len(otelpb.EventPrefix+otelpb.EventAttrPrefix):lIdx], limit)
			// todo wait until LogsQL support search across fields.
			continue

		}
	}
	return result, nil
}

func appendNoExceedN(s []string, item string, n int64) []string {
	if len(s) >= int(n) {
		return s
	}
	return append(s, item)
}

func searchTagValues(ctx context.Context, cp *tracecommon.CommonParams, traceQLStr, tagName string, start, end int64, limit int) ([]string, error) {
	// transform traceQL into LogsQL as filter. It should contain filter only without any pipe.
	filterQuery, err := traceql.ParseQuery(traceQLStr)
	if err != nil {
		filterQuery = defaultNoopFilter
	}

	// exclude queries that contain non-hint pipes (select/by/with are OK to ignore).
	if filterQuery.HasNonHintPipe() {
		return nil, fmt.Errorf("cannot use query pipes in search tag values API: %s", traceQLStr)
	}
	filterQuery.StripHintPipes()

	qStr := fmt.Sprintf(`%s | fields %q | field_values %q | fields %q`,
		filterQuery.String(), tagName, tagName, tagName,
	)

	q, err := logstorage.ParseQueryAtTimestamp(qStr, time.Now().UnixNano())
	if err != nil {
		return nil, fmt.Errorf("cannot parse query [%s]: %s", qStr, err)
	}
	q.AddTimeFilter(start, end)
	q.AddPipeOffsetLimit(0, uint64(limit))

	values, err := singleFieldQueryHelper(ctx, q, cp, limit)
	if err != nil {
		return nil, err
	}

	// Map raw OpenTelemetry integers in StatusCode, SpanKind to the
	// lowercase string names that Tempo returns from this endpoint, so the
	// Grafana Tempo datasource displays "ok"/"error"/"unset", "client"/"server"/... instead of ints.
	switch tagName {
	case otelpb.StatusCodeField:
		for i, v := range values {
			values[i] = traceql.StatusCodeToName(v)
		}
	case otelpb.KindField:
		for i, v := range values {
			values[i] = traceql.SpanKindToName(v)
		}
	}
	return values, nil
}

// singleFieldQueryHelper execute queries which contains only a single field in response, and return as []string.
// it's useful for queries looking for `field_name`s or `field_value`s.
func singleFieldQueryHelper(ctx context.Context, q *logstorage.Query, cp *tracecommon.CommonParams, limit int) ([]string, error) {
	resultList := make([]string, 0, limit)
	writeBlock := func(_ uint, db *logstorage.DataBlock) {
		columns := db.GetColumns(false)
		if len(columns) != 1 {
			logger.Panicf("BUG: unexpected column(s) returned for singleFieldQueryHelper: %v", columns)
		}

		for _, v := range columns[0].Values {
			if v != "" {
				resultList = append(resultList, strings.Clone(v))
			}
		}
	}

	cp.Query = q
	qctx := cp.NewQueryContext(ctx)
	defer cp.UpdatePerQueryStatsMetrics()

	if err := vtstorage.RunQuery(qctx, writeBlock); err != nil {
		return nil, err
	}

	return resultList, nil
}

func searchTraces(ctx context.Context, cp *tracecommon.CommonParams, traceQLStr string, start, end time.Time, limit, spss int) ([]traceSummary, error) {
	// transform traceQL into LogsQL as filter. It should contain filter only without any pipe.
	filterQuery, err := traceql.ParseQuery(traceQLStr)
	if err != nil {
		// Return empty results for malformed queries (e.g., "duration > " with no value)
		// rather than erroring, since Grafana may send incomplete filters during user editing.
		return nil, nil
	}

	// exclude queries that contain non-hint pipes (select/by/with are OK to ignore).
	if filterQuery.HasNonHintPipe() {
		return nil, fmt.Errorf("cannot use query pipes in search tag values API: %s", traceQLStr)
	}
	filterQuery.StripHintPipes()

	_, rows, err := GetTraceList(ctx, cp, filterQuery, start, end, limit)
	if err != nil {
		return nil, err
	}

	result, err := summarySearchTracesResult(ctx, rows, spss)
	if err != nil {
		return nil, err
	}

	return result, nil
}

type traceSummary struct {
	rootSpan spanSummary
	spanSet  []spanSummary
}

type spanSummary struct {
	traceID           string
	spanID            string
	parentSpanID      string
	name              string
	serviceName       string
	startTimeUnixNano int64
	endTimeUnixNano   int64
	attributes        []attribute
}

type attribute struct {
	key  string
	vStr string
}

func summarySearchTracesResult(ctx context.Context, rows []*tracecommon.Row, limit int) ([]traceSummary, error) {
	traceMap := make(map[string]traceSummary)

	for _, row := range rows {
		var traceID, serviceName, spanName, spanID, parentSpanID string
		var startTimeUnixNano, endTimeUnixNano int64
		var err error
		var attributes []attribute
		for _, field := range row.Fields {
			switch field.Name {
			case otelpb.ResourceAttrServiceName:
				serviceName = field.Value
			case otelpb.TraceIDField:
				traceID = field.Value
			case otelpb.NameField:
				spanName = field.Value
			case otelpb.SpanIDField:
				spanID = field.Value
			case otelpb.ParentSpanIDField:
				parentSpanID = field.Value
			case otelpb.StartTimeUnixNanoField:
				startTimeUnixNano, err = strconv.ParseInt(field.Value, 10, 64)
				if err != nil {
					return nil, err
				}
			case otelpb.EndTimeUnixNanoField:
				endTimeUnixNano, err = strconv.ParseInt(field.Value, 10, 64)
				if err != nil {
					return nil, err
				}
			default:
				// span attributes
				if strings.HasPrefix(field.Name, otelpb.ResourceAttrPrefix) { // resource attributes
					attributes = append(attributes, attribute{
						key:  strings.TrimPrefix(field.Name, otelpb.ResourceAttrPrefix),
						vStr: field.Value,
					})
				} else if strings.HasPrefix(field.Name, otelpb.SpanAttrPrefixField) {
					attributes = append(attributes, attribute{
						key:  strings.TrimPrefix(field.Name, otelpb.SpanAttrPrefixField),
						vStr: field.Value,
					})
				}
			}
		}

		if traceID == "" {
			return nil, fmt.Errorf("trace ID not found for a span %v", row)
		}

		// get the trace summary for this trace
		trace, ok := traceMap[traceID]
		if !ok {
			trace = traceSummary{
				rootSpan: spanSummary{
					startTimeUnixNano: math.MaxInt64,
					serviceName:       "<root span not yet received>",
				},
			}
		}

		span := spanSummary{
			traceID:           traceID,
			spanID:            spanID,
			parentSpanID:      parentSpanID,
			name:              spanName,
			serviceName:       serviceName,
			startTimeUnixNano: startTimeUnixNano,
			endTimeUnixNano:   endTimeUnixNano,
			attributes:        attributes,
		}

		trace.rootSpan.traceID = traceID
		trace.rootSpan.startTimeUnixNano = min(trace.rootSpan.startTimeUnixNano, span.startTimeUnixNano)
		trace.rootSpan.endTimeUnixNano = max(trace.rootSpan.endTimeUnixNano, span.endTimeUnixNano)

		// if it's the root span
		if parentSpanID == "" {
			// keep the time range collected so far, since other spans may start before or end after the root span.
			startTime, endTime := trace.rootSpan.startTimeUnixNano, trace.rootSpan.endTimeUnixNano
			trace.rootSpan = span
			trace.rootSpan.startTimeUnixNano = startTime
			trace.rootSpan.endTimeUnixNano = endTime
		}
		if len(trace.spanSet) < limit {
			trace.spanSet = append(trace.spanSet, span)
		}

		// trace is not a pointer so it must be put back to the map.
		traceMap[traceID] = trace
	}

	resultList := make([]traceSummary, 0, len(traceMap))
	for _, summary := range traceMap {
		resultList = append(resultList, summary)
	}
	return resultList, nil
}

type commonAPIParam struct {
	q     string
	start time.Time
	end   time.Time
	limit int
}

// parseTempoAPIParam parse Tempo request.
func parseTempoAPIParam(_ context.Context, r *http.Request, allowDefaultTime bool, maxLimit int) (*commonAPIParam, error) {
	// default params
	p := &commonAPIParam{
		q:     "{}",
		start: time.Time{},
		end:   time.Time{},
		limit: 100,
	}

	if allowDefaultTime {
		p.start = time.Now().Add(-*tracecommon.TraceFieldsLookbehind)
		p.end = time.Now()
	}

	q := r.URL.Query()

	start := q.Get("start")
	if start != "" {
		ts, ok := timeutil.TryParseUnixTimestamp(start)
		if !ok {
			return nil, fmt.Errorf("cannot parse start timestamp: %s", start)
		}
		p.start = time.Unix(ts/1e9, 0)
	}
	end := q.Get("end")
	if end != "" {
		ts, ok := timeutil.TryParseUnixTimestamp(end)
		if !ok {
			return nil, fmt.Errorf("cannot parse end timestamp: %s", end)
		}
		p.end = time.Unix(ts/1e9, 0)
	}
	if p.start.After(p.end) {
		p.start = p.end.Add(-10 * time.Minute)
	}

	limit := q.Get("limit")
	if limit != "" {
		l, err := strconv.Atoi(limit)
		if err != nil {
			return nil, fmt.Errorf("cannot parse limit: %s, err: %v", limit, err)
		}
		// Let's limit this to (0, *tracecommon.TraceMaxTraces] to prevent users from specifying an excessively large value.
		if l > maxLimit {
			p.limit = maxLimit
		} else if l > 0 {
			p.limit = l
		}
	}

	p.q = q.Get("q")

	return p, nil
}
