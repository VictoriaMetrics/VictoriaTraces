package vtstorage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/VictoriaMetrics/VictoriaLogs/lib/logstorage"
	"github.com/VictoriaMetrics/VictoriaMetrics/lib/fs"

	"github.com/VictoriaMetrics/VictoriaTraces/app/vtstorage/common"
)

func TestRunQueryOutOfRetention(t *testing.T) {
	// Create the test storage
	storagePath := t.Name()
	cfg := &logstorage.StorageConfig{
		Retention: 7 * 24 * time.Hour,
	}
	localStorage = logstorage.MustOpenStorage(storagePath, cfg)
	defer func() {
		// Close and delete the test storage
		localStorage.MustClose()
		localStorage = nil
		fs.MustRemoveDir(storagePath)
	}()

	query, _ := logstorage.ParseQuery("*")
	// add a time filter which within the default retention period (7d).
	query.AddTimeFilter(0, time.Now().Add(-retentionPeriod.Duration()+5*time.Second).UnixNano())

	// the query should be executed with empty result.
	qctx := logstorage.NewQueryContext(context.TODO(), &logstorage.QueryStats{}, []logstorage.TenantID{}, query, false, nil)
	if err := RunQuery(qctx, func(workerID uint, db *logstorage.DataBlock) {}); err != nil {
		t.Fatalf("RunQuery returns error for correct query")
	}

	// add a time filter which obviously out of the default retention period (7d).
	query.AddTimeFilter(0, time.Now().Add(-retentionPeriod.Duration()-10*time.Second).UnixNano())

	// the query should stop with ErrOutOfRetention error
	qctx = logstorage.NewQueryContext(context.TODO(), &logstorage.QueryStats{}, []logstorage.TenantID{}, query, false, nil)
	if !errors.Is(RunQuery(qctx, nil), common.ErrOutOfRetention) {
		t.Fatalf("RunQuery fail to returns ErrOutOfRetention for query which with too small endTimestamp")
	}
}

func TestStopDuringForceMerge(t *testing.T) {
	storageDataPathOrig := *storageDataPath
	*storageDataPath = t.Name()
	defer func() {
		fs.MustRemoveDir(*storageDataPath)
		*storageDataPath = storageDataPathOrig
	}()

	// Repeat the test multiple times, since the forced merge may be at any stage when Stop() is called.
	for range 10 {
		initLocalStorage()

		// Create a partition for the forced merge.
		lr := logstorage.GetLogRows(nil, nil, nil, nil, "")
		fields := []logstorage.Field{{Name: "_msg", Value: "foo"}}
		lr.MustAdd(logstorage.TenantID{}, time.Now().UnixNano(), fields, -1)
		localStorage.MustAddRows(lr)
		logstorage.PutLogRows(lr)

		r := httptest.NewRequest(http.MethodPost, "/internal/force_merge", nil)
		w := httptest.NewRecorder()
		if !RequestHandler(w, r) {
			t.Fatalf("the force merge request must be handled")
		}
		if w.Code != http.StatusOK {
			t.Fatalf("unexpected status code; got %d; want %d", w.Code, http.StatusOK)
		}

		Stop()

		if n := activeForceMerges.Get(); n != 0 {
			t.Fatalf("unexpected number of active forced merges after Stop(); got %d; want 0", n)
		}
	}
}
