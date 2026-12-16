package storage

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"metrics-alerting/internal/model"
)

func isolationFloat(value float64) *float64 { return &value }
func isolationInt(value int64) *int64       { return &value }

func isolationMetric(t *testing.T, stor *MemStorage, id, metricType string) *model.Metrics {
	t.Helper()
	metric, ok, err := stor.GetMetric(context.Background(), id, metricType)
	if err != nil || !ok {
		t.Fatalf("GetMetric(%q, %q) = %+v, %t, %v", id, metricType, metric, ok, err)
	}
	return metric
}

func TestMemStorageMetricSnapshotsAreIndependent(t *testing.T) {
	for _, metricType := range []string{model.Gauge, model.Counter} {
		t.Run(metricType, func(t *testing.T) {
			stor := NewMemStorage()
			input := model.Metrics{
				ID: "metric", MType: metricType,
				Value: isolationFloat(10), Delta: isolationInt(20),
			}
			want := &model.Metrics{
				ID: "metric", MType: metricType,
				Value: isolationFloat(10), Delta: isolationInt(20),
			}
			if err := stor.Update(context.Background(), &input); err != nil {
				t.Fatal(err)
			}
			input.ID = "changed input"
			input.MType = "changed type"
			*input.Value = 100
			*input.Delta = 200
			if got := isolationMetric(t, stor, "metric", metricType); !reflect.DeepEqual(got, want) {
				t.Fatalf("mutating input changed storage: got %+v, want %+v", got, want)
			}

			first := isolationMetric(t, stor, "metric", metricType)
			second := isolationMetric(t, stor, "metric", metricType)
			first.ID = "changed output"
			first.MType = "changed type"
			*first.Value = 300
			*first.Delta = 400
			if !reflect.DeepEqual(second, want) {
				t.Fatalf("GetMetric snapshots alias each other: got %+v, want %+v", second, want)
			}
			if got := isolationMetric(t, stor, "metric", metricType); !reflect.DeepEqual(got, want) {
				t.Fatalf("mutating GetMetric result changed storage: got %+v, want %+v", got, want)
			}

			all, err := stor.GetAllMetrics(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			other, err := stor.GetAllMetrics(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			key := metricType + ":metric"
			if len(all) != 1 || !reflect.DeepEqual(all[key], want) {
				t.Fatalf("GetAllMetrics = %+v, want one metric at %q", all, key)
			}
			all[key].ID = "changed map value"
			all[key].MType = "changed type"
			*all[key].Value = 500
			*all[key].Delta = 600
			delete(all, key)
			if !reflect.DeepEqual(other[key], want) {
				t.Fatalf("GetAllMetrics snapshots alias each other: got %+v, want %+v", other[key], want)
			}
			if got := isolationMetric(t, stor, "metric", metricType); !reflect.DeepEqual(got, want) {
				t.Fatalf("mutating GetAllMetrics result changed storage: got %+v, want %+v", got, want)
			}

			// Later updates must not change previously returned snapshots.
			update := model.Metrics{
				ID: "metric", MType: metricType,
				Value: isolationFloat(42), Delta: isolationInt(3),
			}
			if err := stor.Update(context.Background(), &update); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(second, want) || !reflect.DeepEqual(other[key], want) {
				t.Fatalf("updating storage changed an earlier snapshot: metric %+v, map value %+v", second, other[key])
			}
			*update.Value = 700
			*update.Delta = 800
			updatedWant := &model.Metrics{
				ID: "metric", MType: metricType,
				Value: isolationFloat(42), Delta: isolationInt(20),
			}
			if metricType == model.Counter {
				updatedWant.Value = isolationFloat(10)
				updatedWant.Delta = isolationInt(23)
			}
			if got := isolationMetric(t, stor, "metric", metricType); !reflect.DeepEqual(got, updatedWant) {
				t.Fatalf("updated metric = %+v, want %+v", got, updatedWant)
			}
		})
	}
}

func TestMemStorageOptionalScalarFields(t *testing.T) {
	for _, tt := range []struct {
		name    string
		initial model.Metrics
		update  model.Metrics
		want    model.Metrics
	}{
		{
			name:    "gauge absent delta remains absent",
			initial: model.Metrics{MType: model.Gauge, Value: isolationFloat(1)},
			update:  model.Metrics{MType: model.Gauge, Value: isolationFloat(0), Delta: isolationInt(9)},
			want:    model.Metrics{MType: model.Gauge, Value: isolationFloat(0)},
		},
		{
			name:    "gauge zero delta remains present",
			initial: model.Metrics{MType: model.Gauge, Value: isolationFloat(1), Delta: isolationInt(0)},
			update:  model.Metrics{MType: model.Gauge, Value: isolationFloat(0), Delta: isolationInt(9)},
			want:    model.Metrics{MType: model.Gauge, Value: isolationFloat(0), Delta: isolationInt(0)},
		},
		{
			name:    "gauge initial delta is preserved",
			initial: model.Metrics{MType: model.Gauge, Value: isolationFloat(1), Delta: isolationInt(7)},
			update:  model.Metrics{MType: model.Gauge, Value: isolationFloat(2)},
			want:    model.Metrics{MType: model.Gauge, Value: isolationFloat(2), Delta: isolationInt(7)},
		},
		{
			name:    "counter absent value remains absent",
			initial: model.Metrics{MType: model.Counter, Delta: isolationInt(1)},
			update:  model.Metrics{MType: model.Counter, Delta: isolationInt(-1), Value: isolationFloat(9)},
			want:    model.Metrics{MType: model.Counter, Delta: isolationInt(0)},
		},
		{
			name:    "counter zero value remains present",
			initial: model.Metrics{MType: model.Counter, Delta: isolationInt(1), Value: isolationFloat(0)},
			update:  model.Metrics{MType: model.Counter, Delta: isolationInt(-1), Value: isolationFloat(9)},
			want:    model.Metrics{MType: model.Counter, Delta: isolationInt(0), Value: isolationFloat(0)},
		},
		{
			name:    "counter initial value is preserved",
			initial: model.Metrics{MType: model.Counter, Delta: isolationInt(1), Value: isolationFloat(7)},
			update:  model.Metrics{MType: model.Counter, Delta: isolationInt(2)},
			want:    model.Metrics{MType: model.Counter, Delta: isolationInt(3), Value: isolationFloat(7)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stor := NewMemStorage()
			tt.initial.ID, tt.update.ID, tt.want.ID = "metric", "metric", "metric"
			if err := stor.Update(context.Background(), &tt.initial); err != nil {
				t.Fatal(err)
			}
			if err := stor.Update(context.Background(), &tt.update); err != nil {
				t.Fatal(err)
			}
			if got := isolationMetric(t, stor, "metric", tt.want.MType); !reflect.DeepEqual(got, &tt.want) {
				t.Fatalf("metric = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestMemStorageSameIDWithDifferentTypesAndZeroValues(t *testing.T) {
	stor := NewMemStorage()
	metrics := []model.Metrics{
		{ID: "same:id", MType: model.Gauge, Value: isolationFloat(0)},
		{ID: "same:id", MType: model.Counter, Delta: isolationInt(0)},
	}
	if err := stor.UpdateBatch(context.Background(), metrics); err != nil {
		t.Fatal(err)
	}
	// Mutating the batch's scalar pointers must not mutate stored entries.
	*metrics[0].Value = 99
	*metrics[1].Delta = 99
	all, err := stor.GetAllMetrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]*model.Metrics{
		"gauge:same:id":   {ID: "same:id", MType: model.Gauge, Value: isolationFloat(0)},
		"counter:same:id": {ID: "same:id", MType: model.Counter, Delta: isolationInt(0)},
	}
	if !reflect.DeepEqual(all, want) {
		t.Fatalf("metrics = %+v, want %+v", all, want)
	}
	for _, metricType := range []string{model.Gauge, model.Counter} {
		if got := isolationMetric(t, stor, "same:id", metricType); !reflect.DeepEqual(got, want[metricType+":same:id"]) {
			t.Errorf("GetMetric(%s) = %+v, want %+v", metricType, got, want[metricType+":same:id"])
		}
	}
}

func TestMemStoragePersistenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	stor, err := NewPersistentMemStorage(PersistenceConfig{FilePath: path})
	if err != nil {
		t.Fatal(err)
	}
	metrics := []model.Metrics{
		{ID: "same:id", MType: model.Gauge, Value: isolationFloat(0)},
		{ID: "same:id", MType: model.Counter, Delta: isolationInt(0)},
		{ID: "negative", MType: model.Gauge, Value: isolationFloat(-3.5)},
		{ID: "accumulated", MType: model.Counter, Delta: isolationInt(7)},
		{ID: "accumulated", MType: model.Counter, Delta: isolationInt(-2)},
	}
	if err := stor.UpdateBatch(context.Background(), metrics); err != nil {
		t.Fatal(err)
	}
	*metrics[0].Value = 99
	*metrics[1].Delta = 99
	stor.Close()

	restored, err := NewPersistentMemStorage(PersistenceConfig{FilePath: path, Restore: true})
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	got, err := restored.GetAllMetrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]*model.Metrics{
		"gauge:same:id":       {ID: "same:id", MType: model.Gauge, Value: isolationFloat(0)},
		"counter:same:id":     {ID: "same:id", MType: model.Counter, Delta: isolationInt(0)},
		"gauge:negative":      {ID: "negative", MType: model.Gauge, Value: isolationFloat(-3.5)},
		"counter:accumulated": {ID: "accumulated", MType: model.Counter, Delta: isolationInt(5)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored metrics = %+v, want %+v", got, want)
	}
}

func TestMemStorageInvalidBatchLeavesPriorValuesUnchanged(t *testing.T) {
	stor := NewMemStorage()
	initial := []model.Metrics{
		{ID: "gauge", MType: model.Gauge, Value: isolationFloat(42)},
		{ID: "counter", MType: model.Counter, Delta: isolationInt(2)},
	}
	if err := stor.UpdateBatch(context.Background(), initial); err != nil {
		t.Fatal(err)
	}
	invalid := []model.Metrics{
		{ID: "gauge", MType: model.Gauge, Value: isolationFloat(99)},
		{ID: "counter", MType: model.Counter},
	}
	if err := stor.UpdateBatch(context.Background(), invalid); err == nil {
		t.Fatal("batch with a missing counter delta must fail")
	}
	for _, want := range initial {
		if got := isolationMetric(t, stor, want.ID, want.MType); !reflect.DeepEqual(got, &want) {
			t.Errorf("invalid batch changed metric: got %+v, want %+v", got, want)
		}
	}
}
