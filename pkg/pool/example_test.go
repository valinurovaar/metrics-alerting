package pool_test

import (
	"fmt"

	"metrics-alerting/internal/model"
	"metrics-alerting/pkg/pool"
)

func ExamplePool() {
	metrics := pool.New(func() *model.Metrics { return &model.Metrics{} })
	metric := metrics.Get()
	metric.ID = "Alloc"
	metric.MType = model.Gauge
	metrics.Put(metric)

	next := metrics.Get()
	fmt.Println(next.ID == "", next.MType == "")
	metrics.Put(next)
	// Output: true true
}
