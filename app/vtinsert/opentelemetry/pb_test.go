package opentelemetry

import (
	"strings"
	"testing"

	"github.com/VictoriaMetrics/easyproto"
)

func TestDecodeExportTraceServiceRequestAnyValueDepth(t *testing.T) {
	f := func(nestedField uint32, levels int, wantErr bool) {
		t.Helper()

		var m easyproto.Marshaler
		m.MessageMarshaler().AppendString(1, "value")
		value := m.Marshal(nil)
		for i := 0; i < levels; i++ {
			m.Reset()
			container := m.MessageMarshaler().AppendMessage(nestedField)
			if nestedField == 5 { // ArrayValue
				container.AppendBytes(1, value)
			} else { // KeyValueList
				kv := container.AppendMessage(1)
				kv.AppendString(1, "nested")
				kv.AppendBytes(2, value)
			}
			value = m.Marshal(nil)
		}

		m.Reset()
		resource := m.MessageMarshaler().AppendMessage(1).AppendMessage(1)
		attribute := resource.AppendMessage(1)
		attribute.AppendString(1, "root")
		attribute.AppendBytes(2, value)
		src := m.Marshal(nil)

		err := decodeExportTraceServiceRequest(src, nil)
		if wantErr {
			if err == nil || !strings.Contains(err.Error(), "too deep AnyValue nesting") {
				t.Fatalf("expected AnyValue depth error for field %d at %d levels; got %v", nestedField, levels, err)
			}
		} else if err != nil {
			t.Fatalf("unexpected error for field %d at %d levels: %v", nestedField, levels, err)
		}
	}

	f(5, maxAnyValueDepth, false)
	f(5, maxAnyValueDepth+1, true)
	f(6, maxAnyValueDepth, false)
	f(6, maxAnyValueDepth+1, true)
}
