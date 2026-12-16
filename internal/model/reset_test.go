package model

import "testing"

func TestMetricsReset(t *testing.T) {
	delta := int64(42)
	value := 12.5
	metric := Metrics{ID: "Alloc", MType: Gauge, Delta: &delta, Value: &value}
	want := Metrics{Delta: &delta, Value: &value}

	metric.Reset()
	if metric != want {
		t.Errorf("reset metric = %+v, want cleared strings and original pointers %+v", metric, want)
	}
	if delta != 0 || value != 0 {
		t.Errorf("pointed values after reset = %d/%g, want 0/0", delta, value)
	}

	metric.Reset()
	if metric != want || delta != 0 || value != 0 {
		t.Errorf("second reset changed the cleared metric: %+v", metric)
	}
}

func TestMetricsResetPreservesNilPointers(t *testing.T) {
	metric := Metrics{ID: "Frees", MType: Counter}
	metric.Reset()
	if metric != (Metrics{}) {
		t.Errorf("reset metric = %+v, want zero value with nil numeric pointers", metric)
	}
}

func TestMetricsResetNilReceiver(t *testing.T) {
	var metric *Metrics
	metric.Reset()
}
