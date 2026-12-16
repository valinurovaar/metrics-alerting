package model

const (
	// Counter identifies a metric whose signed integer deltas are accumulated.
	Counter = "counter"
	// Gauge identifies a metric whose floating-point value is replaced on update.
	Gauge = "gauge"
)

// Metrics is the JSON representation of a gauge or counter metric.
// Pointer fields distinguish an omitted value from an explicitly supplied zero.
// generate:reset
type Metrics struct {
	// ID is the metric name, unique within its type.
	ID string `json:"id"`
	// MType is [Counter] or [Gauge].
	MType string `json:"type"`
	// Delta is the counter increment on update or accumulated total on read.
	Delta *int64 `json:"delta,omitempty"`
	// Value is the current gauge value.
	Value *float64 `json:"value,omitempty"`
}
