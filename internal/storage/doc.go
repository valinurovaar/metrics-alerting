// Package storage provides in-memory and PostgreSQL metric stores.
// Both identify metrics by type and ID, replace gauge values, and accumulate
// counter deltas. The in-memory store can also persist snapshots to JSON files.
package storage
