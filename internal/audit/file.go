package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
)

// FileObserver appends one JSON event per line to an audit file.
// It serializes writes and Close calls with a mutex. Use NewFileObserver to
// initialize it and Close to release the file when it is no longer needed.
type FileObserver struct {
	mu   sync.Mutex
	file *os.File
}

// NewFileObserver opens path for appending audit events, creating the file with
// permissions 0600 if needed. The parent directory must already exist.
func NewFileObserver(path string) (*FileObserver, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open audit file: %w", err)
	}
	return &FileObserver{file: file}, nil
}

// Notify appends event as a single JSON line. It checks ctx before encoding the
// event and again before writing it; cancellation does not interrupt a write
// that has already started.
func (o *FileObserver) Notify(ctx context.Context, event Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal audit event: %w", err)
	}
	data = append(data, '\n')

	o.mu.Lock()
	defer o.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := o.file.Write(data); err != nil {
		return fmt.Errorf("write audit event: %w", err)
	}
	return nil
}

// Close closes the underlying audit file and returns any file-closing error.
func (o *FileObserver) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.file.Close()
}
