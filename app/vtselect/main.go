package vtselect

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/VictoriaMetrics/VictoriaLogs/lib/logstorage"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/buildinfo"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/cgroup"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/flagutil"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/httpserver"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/logger"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/vmalertproxy"
	"github.com/VictoriaMetrics/metrics"

	"github.com/VictoriaMetrics/VictoriaTraces/app/vtselect/internalselect"
	"github.com/VictoriaMetrics/VictoriaTraces/app/vtselect/logsql"
	"github.com/VictoriaMetrics/VictoriaTraces/app/vtselect/traces/jaeger"
	"github.com/VictoriaMetrics/VictoriaTraces/app/vtselect/traces/tempo"
)

var (
	maxConcurrentRequests = flagutil.NewIntWithDynamicDefault("search.maxConcurrentRequests", getDefaultMaxConcurrentRequests(), "2x CPU cores when there are 4 or fewer; otherwise CPU cores, capped at 16", "The maximum number of concurrent search requests. "+
		"It shouldn't be high, since a single request can saturate all the CPU cores, while many concurrently executed requests may require high amounts of memory. "+
		"See also -search.maxQueueDuration")
	maxQueueDuration = flag.Duration("search.maxQueueDuration", 10*time.Second, "The maximum time the search request waits for execution when -search.maxConcurrentRequests "+
		"limit is reached; see also -search.maxQueryDuration")
	maxQueryDuration = flag.Duration("search.maxQueryDuration", time.Second*30, "The maximum duration for query execution. It can be overridden to a smaller value on a per-query basis via 'timeout' query arg")

	disableSelect         = flag.Bool("select.disable", false, "Whether to disable both /select/* and /internal/select/* HTTP endpoints. Useful for dedicated vtinsert nodes; see also -internalselect.disable")
	disableInternalSelect = flag.Bool("internalselect.disable", false, "Whether to disable /internal/select/* HTTP endpoints")

	enableDelete         = flag.Bool("delete.enable", false, "Whether to enable /delete/* HTTP endpoints")
	enableInternalDelete = flag.Bool("internaldelete.enable", false, "Whether to enable /internal/delete/* HTTP endpoints, which are used by vtselect for deleting spans "+
		"via delete API at vtstorage nodes")
	deleteAuthKey        = flagutil.NewPassword("deleteAuthKey", "authKey, which must be passed in query string to /delete/* . It overrides -httpAuth.* .")
	logSlowQueryDuration = flag.Duration("search.logSlowQueryDuration", 5*time.Second,
		"Log queries with execution time exceeding this value. Zero disables slow query logging")
	vmalertProxyURL = flag.String("vmalert.proxyURL", "", "Optional URL for proxying requests to vmalert; see https://docs.victoriametrics.com/victoriatraces/#vmalert")
)

// InitSecretFlags registers secret flags defined under `vtselect` pkg.
//
// It must be called after flag.Parse and before any logging by main function of an application (e.g. victoria-traces, vtagent).
func InitSecretFlags() {
	flagutil.RegisterSecretFlag("vmalert.proxyURL")
}

func getDefaultMaxConcurrentRequests() int {
	n := cgroup.AvailableCPUs()
	if n <= 4 {
		n *= 2
	}
	if n > 16 {
		// A single request can saturate all the CPU cores, so there is no sense
		// in allowing higher number of concurrent requests - they will just contend
		// for unavailable CPU time.
		n = 16
	}
	return n
}

// Init initializes vtselect
func Init() {
	concurrencyLimitCh = make(chan struct{}, *maxConcurrentRequests)

	vmalertproxy.Init(*vmalertProxyURL)

	internalselect.Init(*logSlowQueryDuration)
}

// Stop stops vtselect
func Stop() {
	internalselect.Stop()

	concurrencyLimitCh = nil
}

var concurrencyLimitCh chan struct{}

var (
	concurrencyLimitReached = metrics.NewCounter(`vt_concurrent_select_limit_reached_total`)
	concurrencyLimitTimeout = metrics.NewCounter(`vt_concurrent_select_limit_timeout_total`)

	_ = metrics.NewGauge(`vt_concurrent_select_capacity`, func() float64 {
		return float64(cap(concurrencyLimitCh))
	})
	_ = metrics.NewGauge(`vt_concurrent_select_current`, func() float64 {
		return float64(len(concurrencyLimitCh))
	})
)

//go:embed vmui
var vmuiFiles embed.FS

var vmuiFileServer = http.FileServer(http.FS(vmuiFiles))

// IsAuthKeyProtectedPath returns true for paths, which verify the corresponding -*AuthKey flag
// on their own at RequestHandler().
func IsAuthKeyProtectedPath(r *http.Request) bool {
	path := strings.ReplaceAll(r.URL.Path, "//", "/")
	return strings.HasPrefix(path, "/delete/")
}

// RequestHandler handles select requests for VictoriaTraces
func RequestHandler(w http.ResponseWriter, r *http.Request) bool {
	path := strings.ReplaceAll(r.URL.Path, "//", "/")

	if strings.HasPrefix(path, "/delete/") {
		// The paths reported by IsAuthKeyProtectedPath() must verify the -*AuthKey before any other check.
		if !httpserver.CheckAuthFlag(w, r, deleteAuthKey) {
			return true
		}
		if !*enableDelete {
			httpserver.Errorf(w, r, "requests to /delete/* are disabled; pass -delete.enable command-line flag for enabling them")
			return true
		}
		deleteHandler(w, r, path)
		return true
	}

	if strings.HasPrefix(path, "/select/") {
		if *disableSelect {
			httpserver.Errorf(w, r, "requests to /select/* are disabled with -select.disable command-line flag")
			return true
		}

		return selectHandler(w, r, path)
	}

	if strings.HasPrefix(path, "/internal/delete/") {
		if !*enableInternalDelete {
			httpserver.Errorf(w, r, "requests to /internal/delete/* are disabled; pass -internaldelete.enable command-line flag for enabling them; "+
				"see https://docs.victoriametrics.com/victorialogs/#how-to-delete-logs")
			return true
		}
		internalselect.RequestHandler(r.Context(), w, r, path)
		return true
	}

	if strings.HasPrefix(path, "/internal/select/") {
		if *disableInternalSelect {
			httpserver.Errorf(w, r, "requests to /internal/select/* are disabled with -internalselect.disable command-line flag")
			return true
		}
		if *disableSelect {
			httpserver.Errorf(w, r, "requests to /internal/select/* are disabled with -select.disable command-line flag")
			return true
		}
		internalselect.RequestHandler(r.Context(), w, r, path)
		return true
	}

	return false
}

func selectHandler(w http.ResponseWriter, r *http.Request, path string) bool {
	ctx := r.Context()

	if path == "/select/buildinfo" {
		httpserver.EnableCORS(w, r)

		if r.Method != http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusMethodNotAllowed)
			fmt.Fprintf(w, `{"status":"error","msg":"method %q isn't allowed"}`, r.Method)
			return true
		}

		v := buildinfo.ShortVersion()
		if v == "" {
			// buildinfo.ShortVersion() may return empty result for builds without tags
			v = buildinfo.Version
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"status":"success","data":{"version":%q}}`, v)
		return true
	}

	if path == "/select/vmui" {
		// VMUI access via incomplete url without `/` in the end. Redirect to complete url.
		// Use relative redirect, since the hostname and path prefix may be incorrect if VictoriaTraces
		// is hidden behind vmauth or similar proxy.
		_ = r.ParseForm()
		newURL := "vmui/?" + r.Form.Encode()
		httpserver.Redirect(w, newURL)
		return true
	}
	if strings.HasPrefix(path, "/select/vmui/") {
		if strings.HasPrefix(path, "/select/vmui/static/") {
			// Allow clients caching static contents for long period of time, since it shouldn't change over time.
			// Path to static contents (such as js and css) must be changed whenever its contents is changed.
			// See https://developer.chrome.com/docs/lighthouse/performance/uses-long-cache-ttl/
			w.Header().Set("Cache-Control", "max-age=31536000")
		}
		r.URL.Path = strings.TrimPrefix(path, "/select")
		vmuiFileServer.ServeHTTP(w, r)
		return true
	}

	if path == "/select/logsql/tail" {
		logsqlTailRequests.Inc()
		// Process live tailing request without timeout, since it is OK to run live tailing requests for very long time.
		// Also do not apply concurrency limit to tail requests, since these limits are intended for non-tail requests.
		logsql.ProcessLiveTailRequest(ctx, w, r)
		return true
	}
	if strings.HasPrefix(path, "/select/vmalert/") {
		vmalertRequests.Inc()
		if len(*vmalertProxyURL) == 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, "%s", `{"status":"error","msg":"the '-vmalert.proxyURL' command-line flag must be configured; `+
				`see https://docs.victoriametrics.com/victorialogs/#vmalert"}`)
			return true
		}
		path = strings.TrimPrefix(path, "/select")
		vmalertproxy.HandleRequest(w, r, path)
		return true
	}

	// Limit the number of concurrent queries, which can consume big amounts of CPU time.
	startTime := time.Now()
	d, err := getMaxQueryDuration(r)
	if err != nil {
		httpserver.Errorf(w, r, "%s", err)
		return true
	}
	ctxWithTimeout, cancel := context.WithTimeout(ctx, d)
	defer cancel()

	if !incRequestConcurrency(ctxWithTimeout, w, r) {
		return true
	}
	defer decRequestConcurrency()

	waitDuration := time.Since(startTime)

	// The Jaeger and Tempo handlers read the path from r.URL.Path, so it must be normalized.
	r.URL.Path = path
	if strings.HasPrefix(path, "/select/jaeger/") {
		// Jaeger HTTP APIs for distributed tracing.
		// Could be used by Grafana Jaeger datasource, Jaeger UI, and more.
		return jaeger.RequestHandler(ctxWithTimeout, w, r)
	} else if strings.HasPrefix(path, "/select/tempo/") {
		return tempo.RequestHandler(ctxWithTimeout, w, r)
	}

	ok := processSelectRequest(ctxWithTimeout, w, r, path)
	if !ok {
		return false
	}

	// Log slow queries
	if *logSlowQueryDuration > 0 {
		d := time.Since(startTime)
		if d >= *logSlowQueryDuration {
			remoteAddr := httpserver.GetQuotedRemoteAddr(r)
			requestURI := httpserver.GetRequestURI(r)
			logger.Warnf("slow query according to -search.logSlowQueryDuration=%s: remoteAddr=%s, totalDuration=%.3f seconds, waitDuration=%.3f seconds; requestURI: %q",
				*logSlowQueryDuration, remoteAddr, d.Seconds(), waitDuration.Seconds(), requestURI)
			slowQueries.Inc()
		}
	}

	logRequestErrorIfNeeded(ctxWithTimeout, w, r, startTime)
	return true
}

func incRequestConcurrency(ctx context.Context, w http.ResponseWriter, r *http.Request) bool {
	select {
	case concurrencyLimitCh <- struct{}{}:
		// Fast path - there is a free slot in the concurrency limiter for executing the request.
		return true
	default:
		// Slow path - there are no free slots in the concurrency limiter for executing the request.
		// Wait for up to *maxQueueDuration for the query execution.
		ctxWithTimeout, cancel := context.WithTimeout(ctx, *maxQueueDuration)
		defer cancel()

		startTime := time.Now()

		concurrencyLimitReached.Inc()
		select {
		case concurrencyLimitCh <- struct{}{}:
			return true
		case <-ctxWithTimeout.Done():
			switch ctxWithTimeout.Err() {
			case context.Canceled:
				remoteAddr := httpserver.GetQuotedRemoteAddr(r)
				requestURI := httpserver.GetRequestURI(r)
				logger.Infof("client has canceled the pending request after %.3f seconds: remoteAddr=%s, requestURI: %q",
					time.Since(startTime).Seconds(), remoteAddr, requestURI)
			case context.DeadlineExceeded:
				concurrencyLimitTimeout.Inc()
				err := &httpserver.ErrorWithStatusCode{
					Err: fmt.Errorf("couldn't start executing the request in %.3f seconds, since -search.maxConcurrentRequests=%d concurrent requests "+
						"are executed. Possible solutions: to reduce query load; to add more compute resources to the server; "+
						"to increase -search.maxQueueDuration=%s; to increase -search.maxQueryDuration=%s; to increase -search.maxConcurrentRequests; "+
						"to pass bigger value to 'timeout' query arg",
						time.Since(startTime).Seconds(), *maxConcurrentRequests, maxQueueDuration, maxQueryDuration),
					StatusCode: http.StatusServiceUnavailable,
				}
				httpserver.Errorf(w, r, "%s", err)
			}
			return false
		}
	}
}

func decRequestConcurrency() {
	<-concurrencyLimitCh
}

// getMaxQueryDuration returns the maximum duration for query from r.
func getMaxQueryDuration(r *http.Request) (time.Duration, error) {
	s := r.FormValue("timeout")
	if s == "" {
		s = "0s"
	}
	nsecs, ok := logstorage.TryParseDuration(s)
	if !ok {
		return 0, fmt.Errorf("cannot parse duration at 'timeout=%s' arg", s)
	}
	d := time.Duration(nsecs)
	if d <= 0 || d > *maxQueryDuration {
		d = *maxQueryDuration
	}
	return d, nil
}
