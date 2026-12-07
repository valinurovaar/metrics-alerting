// Package handler provides HTTP endpoints for collecting and querying metrics.
//
// Use [NewMetricsServer] with a metric storage implementation, configure its
// signing key and audit observer, then serve the router from [MetricsServer.Routes].
// The router supports URL and JSON updates, batch updates, plain text and JSON
// lookups, an HTML list of metrics, and a database health check at /ping.
package handler
