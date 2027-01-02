package traceql

// TraceFilter is a filter for span, e.g. `{...}`
type filterTrace struct {
	andFilter filter
}

func (f *filterTrace) String() string {
	s := f.andFilter.String()
	if s == "" {
		return "*"
	}
	return s
}

func (f *filterTrace) GetTraceDurationFilters() []*filterCommon {
	return f.andFilter.GetTraceDurationFilters()
}
