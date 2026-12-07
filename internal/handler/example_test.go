package handler_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"go.uber.org/zap"

	"metrics-alerting/internal/handler"
	"metrics-alerting/internal/storage"
)

// Counters accumulate the deltas submitted through the URL endpoint.
func ExampleMetricsServer_UpdateHandler() {
	router := handler.NewMetricsServer(storage.NewMemStorage(), zap.NewNop()).Routes()

	for _, delta := range []string{"10", "5"} {
		request := httptest.NewRequest(http.MethodPost, "/update/counter/PollCount/"+delta, nil)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		fmt.Println(response.Code, strings.TrimSpace(response.Body.String()))
	}

	request := httptest.NewRequest(http.MethodGet, "/value/counter/PollCount", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	fmt.Println(response.Code, response.Body.String())

	// Output:
	// 200 OK
	// 200 OK
	// 200 15
}

// A gauge update replaces the previous value. Reading an unknown metric returns 404.
func ExampleMetricsServer_GetValueHandler() {
	router := handler.NewMetricsServer(storage.NewMemStorage(), zap.NewNop()).Routes()

	for _, value := range []string{"42.5", "43.25"} {
		request := httptest.NewRequest(http.MethodPost, "/update/gauge/Alloc/"+value, nil)
		router.ServeHTTP(httptest.NewRecorder(), request)
	}

	request := httptest.NewRequest(http.MethodGet, "/value/gauge/Alloc", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	fmt.Println(response.Code, response.Header().Get("Content-Type"), response.Body.String())

	request = httptest.NewRequest(http.MethodGet, "/value/gauge/Unknown", nil)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	fmt.Println(response.Code)

	// Output:
	// 200 text/plain 43.25
	// 404
}

// The JSON update endpoint accepts one metric and echoes the submitted metric.
func ExampleMetricsServer_UpdateJSONHandler() {
	router := handler.NewMetricsServer(storage.NewMemStorage(), zap.NewNop()).Routes()

	body := strings.NewReader(`{"id":"Alloc","type":"gauge","value":42.5}`)
	request := httptest.NewRequest(http.MethodPost, "/update/", body)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	fmt.Println(response.Code, response.Header().Get("Content-Type"))
	fmt.Print(response.Body.String())

	// Output:
	// 200 application/json
	// {"id":"Alloc","type":"gauge","value":42.5}
}

// A JSON lookup returns the stored counter total, rather than the latest delta.
func ExampleMetricsServer_PostValueJSONHandler() {
	router := handler.NewMetricsServer(storage.NewMemStorage(), zap.NewNop()).Routes()

	for _, body := range []string{
		`{"id":"PollCount","type":"counter","delta":10}`,
		`{"id":"PollCount","type":"counter","delta":5}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/update/", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), request)
	}

	body := strings.NewReader(`{"id":"PollCount","type":"counter"}`)
	request := httptest.NewRequest(http.MethodPost, "/value/", body)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	fmt.Println(response.Code, response.Header().Get("Content-Type"))
	fmt.Print(response.Body.String())

	// Output:
	// 200 application/json
	// {"id":"PollCount","type":"counter","delta":15}
}

// A batch can update gauges and counters in a single JSON request.
func ExampleMetricsServer_UpdateBatchHandler() {
	router := handler.NewMetricsServer(storage.NewMemStorage(), zap.NewNop()).Routes()

	body := strings.NewReader(`[
		{"id":"Alloc","type":"gauge","value":42.5},
		{"id":"PollCount","type":"counter","delta":3}
	]`)
	request := httptest.NewRequest(http.MethodPost, "/updates/", body)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	fmt.Println(response.Code, response.Header().Get("Content-Type"), response.Body.String())

	for _, path := range []string{"/value/gauge/Alloc", "/value/counter/PollCount"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		fmt.Println(path, response.Code, response.Body.String())
	}

	// Output:
	// 200 application/json {}
	// /value/gauge/Alloc 200 42.5
	// /value/counter/PollCount 200 3
}

// The root endpoint returns an HTML table of the stored metrics.
func ExampleMetricsServer_ListHandler() {
	router := handler.NewMetricsServer(storage.NewMemStorage(), zap.NewNop()).Routes()

	body := strings.NewReader(`[
		{"id":"Alloc","type":"gauge","value":42.5},
		{"id":"PollCount","type":"counter","delta":3}
	]`)
	request := httptest.NewRequest(http.MethodPost, "/updates/", body)
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(httptest.NewRecorder(), request)

	request = httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	fmt.Println(response.Code, response.Header().Get("Content-Type"))
	// Rows can appear in any order because storage returns a map.
	fmt.Println(strings.Contains(response.Body.String(), "<td>gauge</td><td>Alloc</td><td>42.5</td>"))
	fmt.Println(strings.Contains(response.Body.String(), "<td>counter</td><td>PollCount</td><td>3</td>"))

	// Output:
	// 200 text/html
	// true
	// true
}

// healthyDatabase is a local stand-in for a successful database connection.
// The example does not open a real database or listen on a network socket.
type healthyDatabase struct{}

func (healthyDatabase) PingContext(ctx context.Context) error {
	return ctx.Err()
}

// Ping succeeds with a healthy database and fails when no database is configured.
func ExampleMetricsServer_PingHandler() {
	server := handler.NewMetricsServer(storage.NewMemStorage(), zap.NewNop(), healthyDatabase{})
	request := httptest.NewRequest(http.MethodGet, "/ping", nil)
	response := httptest.NewRecorder()
	server.Routes().ServeHTTP(response, request)
	fmt.Println("Healthy database:", response.Code)

	server = handler.NewMetricsServer(storage.NewMemStorage(), zap.NewNop())
	request = httptest.NewRequest(http.MethodGet, "/ping", nil)
	response = httptest.NewRecorder()
	server.Routes().ServeHTTP(response, request)
	fmt.Println("No database:", response.Code)
	fmt.Print(response.Body.String())

	// Output:
	// Healthy database: 200
	// No database: 500
	// database connection failed
}
