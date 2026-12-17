package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"metrics-alerting/internal/model"
)

// Storage stores metrics identified by their type and ID.
// Gauge updates replace the previous value; counter updates add to the total.
type Storage interface {
	// Update validates and stores one metric.
	Update(ctx context.Context, metric *model.Metrics) error
	// UpdateBatch validates all metrics before applying the batch.
	UpdateBatch(ctx context.Context, metrics []model.Metrics) error
	// GetMetric returns a detached metric and whether it exists.
	// A missing metric is reported as (nil, false, nil).
	GetMetric(ctx context.Context, id string, mType string) (*model.Metrics, bool, error)
	// GetAllMetrics returns detached metrics keyed by "type:id".
	GetAllMetrics(ctx context.Context) (map[string]*model.Metrics, error)
}

// PersistenceConfig configures JSON file persistence for MemStorage.
type PersistenceConfig struct {
	// FilePath is the snapshot path. An empty path defaults to "metrics.json".
	FilePath string

	// Restore loads an existing snapshot when the storage is created.
	// A missing snapshot is treated as an empty store.
	Restore bool

	// StoreInterval is the delay between background saves. Zero or a negative
	// duration saves synchronously after every successful in-memory update.
	StoreInterval time.Duration
}

type metricDTO struct {
	ID    string   `json:"id"`
	MType string   `json:"type"`
	Value *float64 `json:"value,omitempty"`
	Delta *int64   `json:"delta,omitempty"`
}

type memMetricKey struct {
	mType string
	id    string
}

// metricValue owns numeric data instead of retaining caller-owned pointers.
// Presence flags preserve optional fields, including explicit zero values.
type metricValue struct {
	value    float64
	delta    int64
	hasValue bool
	hasDelta bool
}

// metricSnapshot keeps a detached public metric and its optional numbers in a
// single allocation. Mutating a returned metric cannot affect stored values.
type metricSnapshot struct {
	metric model.Metrics
	value  float64
	delta  int64
}

func (v metricValue) snapshot(key memMetricKey) *model.Metrics {
	snapshot := &metricSnapshot{
		metric: model.Metrics{ID: key.id, MType: key.mType},
		value:  v.value,
		delta:  v.delta,
	}
	if v.hasValue {
		snapshot.metric.Value = &snapshot.value
	}
	if v.hasDelta {
		snapshot.metric.Delta = &snapshot.delta
	}
	return &snapshot.metric
}

func memoryMetricKey(mType, id string) memMetricKey {
	// Reuse the two type constants rather than retaining a decoded type string
	// for every metric inserted from a request or a persistence file.
	switch mType {
	case model.Gauge:
		mType = model.Gauge
	case model.Counter:
		mType = model.Counter
	}
	return memMetricKey{mType: mType, id: id}
}

// MemStorage is a concurrency-safe metric store with optional file persistence.
// Use NewMemStorage or NewPersistentMemStorage to initialize it.
// Stored metrics and returned snapshots do not share caller-owned pointers.
type MemStorage struct {
	mu      sync.RWMutex
	saveMu  sync.Mutex
	metrics map[memMetricKey]metricValue

	path     string
	interval time.Duration

	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// NewMemStorage returns an empty metric store with file persistence disabled.
func NewMemStorage() *MemStorage {
	return &MemStorage{
		metrics: make(map[memMetricKey]metricValue),
	}
}

// NewPersistentMemStorage creates a metric store with JSON file persistence.
// It restores an existing snapshot if configured and returns any restore error.
// A positive StoreInterval starts background saves whose errors are ignored.
// Call Close to stop background saves, write a final snapshot, and check errors.
func NewPersistentMemStorage(cfg PersistenceConfig) (*MemStorage, error) {
	if cfg.FilePath == "" {
		cfg.FilePath = "metrics.json"
	}

	if cfg.StoreInterval < 0 {
		cfg.StoreInterval = 0
	}

	s := &MemStorage{
		metrics:  make(map[memMetricKey]metricValue),
		path:     cfg.FilePath,
		interval: cfg.StoreInterval,
	}

	if cfg.Restore {
		if err := s.load(); err != nil {
			return nil, fmt.Errorf("load metrics from %s: %w", cfg.FilePath, err)
		}
	}

	if cfg.StoreInterval > 0 {
		s.stop = make(chan struct{})
		s.wg.Add(1)
		go s.autoSave(cfg.StoreInterval)
	}

	return s, nil
}

// Update validates metric and checks ctx before replacing a gauge value or
// adding a counter delta. A synchronous save error is returned after the
// in-memory change and does not roll it back.
func (s *MemStorage) Update(ctx context.Context, metric *model.Metrics) error {
	if err := validateMetric(metric); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.updateLocked(metric)
	s.mu.Unlock()
	if s.path != "" && s.interval == 0 {
		return s.Save()
	}
	return nil
}

// UpdateBatch validates the entire batch and checks ctx before changing metrics.
// Updates are applied in slice order under one lock, so readers cannot observe
// a partially applied batch. An empty batch is a no-op. A synchronous save error
// is returned after the in-memory changes and does not roll them back.
func (s *MemStorage) UpdateBatch(ctx context.Context, metrics []model.Metrics) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for i := range metrics {
		if err := validateMetric(&metrics[i]); err != nil {
			return err
		}
	}
	if len(metrics) == 0 {
		return nil
	}
	s.mu.Lock()
	for i := range metrics {
		s.updateLocked(&metrics[i])
	}
	s.mu.Unlock()
	if s.path != "" && s.interval == 0 {
		return s.Save()
	}
	return nil
}

func (s *MemStorage) updateLocked(metric *model.Metrics) {
	key := memoryMetricKey(metric.MType, metric.ID)
	value, exists := s.metrics[key]
	if !exists {
		if metric.Value != nil {
			value.value, value.hasValue = *metric.Value, true
		}
		if metric.Delta != nil {
			value.delta, value.hasDelta = *metric.Delta, true
		}
	} else if key.mType == model.Counter {
		value.delta += *metric.Delta
		value.hasDelta = true
	} else {
		value.value, value.hasValue = *metric.Value, true
	}
	s.metrics[key] = value
}

// GetMetric returns a detached snapshot of the metric identified by id and mType.
// It returns (nil, false, nil) if the metric does not exist, or ctx.Err() if the
// context is already canceled.
func (s *MemStorage) GetMetric(ctx context.Context, id string, mType string) (*model.Metrics, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	key := memoryMetricKey(mType, id)

	metric, ok := s.metrics[key]
	if !ok {
		return nil, false, nil
	}

	return metric.snapshot(key), true, nil
}

// GetAllMetrics returns a detached snapshot keyed by "type:id".
// Changes to the returned map or metrics do not affect the store.
// It returns ctx.Err() if the context is already canceled.
func (s *MemStorage) GetAllMetrics(ctx context.Context) (map[string]*model.Metrics, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make(map[string]*model.Metrics, len(s.metrics))

	for k, v := range s.metrics {
		result[metricKey(k.mType, k.id)] = v.snapshot(k)
	}

	return result, nil
}

// Save writes a JSON snapshot sorted by metric type and ID through a temporary
// file, then renames it over the configured snapshot path. It returns encoding
// or filesystem errors and is a no-op when file persistence is disabled.
func (s *MemStorage) Save() error {
	if s.path == "" {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.RLock()

	dtos := make([]metricDTO, 0, len(s.metrics))

	for key, value := range s.metrics {
		dto := metricDTO{
			ID:    key.id,
			MType: key.mType,
		}

		if value.hasValue {
			v := value.value
			dto.Value = &v
		}

		if value.hasDelta {
			d := value.delta
			dto.Delta = &d
		}

		dtos = append(dtos, dto)
	}

	s.mu.RUnlock()

	sort.Slice(dtos, func(i, j int) bool {
		if dtos[i].MType != dtos[j].MType {
			return dtos[i].MType < dtos[j].MType
		}

		return dtos[i].ID < dtos[j].ID
	})

	data, err := json.MarshalIndent(dtos, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal metrics: %w", err)
	}

	data = append(data, '\n')

	dir := filepath.Dir(s.path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create directory %s: %w", dir, err)
		}
	}

	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}

	tmpName := tmp.Name()

	defer func() {
		_ = os.Remove(tmpName)
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temporary file: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary file: %w", err)
	}

	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("replace storage file: %w", err)
	}

	return nil
}

// Close stops background saves, waits for them to finish, and writes a final
// snapshot. It returns the final save error and is a no-op for memory-only stores.
// Stop metric updates before calling Close so the snapshot includes every update.
// Repeated or concurrent calls are safe; each call attempts a final snapshot.
func (s *MemStorage) Close() error {
	if s.stop != nil {
		s.stopOnce.Do(func() {
			close(s.stop)
		})

		s.wg.Wait()
	}

	return s.Save()
}

func (s *MemStorage) load() error {
	if s.path == "" {
		return nil
	}

	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		return err
	}

	var dtos []metricDTO
	if err := json.Unmarshal(data, &dtos); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, dto := range dtos {
		if dto.ID == "" {
			continue
		}

		if dto.MType != model.Gauge && dto.MType != model.Counter {
			continue
		}

		var value metricValue
		switch dto.MType {
		case model.Gauge:
			if dto.Value == nil {
				continue
			}
			value.value, value.hasValue = *dto.Value, true
		case model.Counter:
			if dto.Delta == nil {
				continue
			}
			value.delta, value.hasDelta = *dto.Delta, true
		}

		s.metrics[memoryMetricKey(dto.MType, dto.ID)] = value
	}

	return nil
}

func (s *MemStorage) autoSave(interval time.Duration) {
	defer s.wg.Done()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			_ = s.Save()
		case <-s.stop:
			return
		}
	}
}

func metricKey(mType, id string) string {
	return mType + ":" + id
}

func validateMetric(metric *model.Metrics) error {
	if metric == nil {
		return errors.New("metric is nil")
	}
	if metric.ID == "" {
		return errors.New("metric id is required")
	}
	if metric.MType != model.Gauge && metric.MType != model.Counter {
		return errors.New("invalid metric type")
	}
	if metric.MType == model.Gauge && metric.Value == nil {
		return errors.New("gauge value is required")
	}
	if metric.MType == model.Counter && metric.Delta == nil {
		return errors.New("counter delta is required")
	}
	return nil
}
