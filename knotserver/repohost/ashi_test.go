package repohost

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestAshiDriverUsesLoopbackLifecycleAPI(t *testing.T) {
	socketFile, err := os.CreateTemp("", "ashi-*.sock")
	if err != nil {
		t.Fatalf("create socket name: %v", err)
	}
	socketPath := socketFile.Name()
	socketFile.Close()
	os.Remove(socketPath)
	t.Cleanup(func() { os.Remove(socketPath) })
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	type request struct {
		method string
		path   string
		body   map[string]string
	}
	var mu sync.Mutex
	var requests []request
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			captured := request{method: r.Method, path: r.URL.Path}
			if r.Body != nil && r.ContentLength != 0 {
				if err := json.NewDecoder(r.Body).Decode(&captured.body); err != nil {
					t.Errorf("decode request: %v", err)
				}
			}
			mu.Lock()
			requests = append(requests, captured)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}),
	}
	go func() {
		_ = server.Serve(listener)
	}()
	t.Cleanup(func() { server.Close() })

	driver := NewAshiDriver(socketPath)
	repoDID := "did:plc:native"
	if err := driver.Create(t.Context(), CreateRequest{
		RepoDid:         repoDID,
		DefaultBookmark: "main",
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := driver.Inspect(t.Context(), repoDID, ""); err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if err := driver.SetDefaultBookmark(t.Context(), repoDID, "", "trunk"); err != nil {
		t.Fatalf("SetDefaultBookmark: %v", err)
	}
	if err := driver.Delete(t.Context(), repoDID, ""); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := driver.Restore(t.Context(), repoDID, ""); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 5 {
		t.Fatalf("requests = %d, want 5", len(requests))
	}
	expected := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/v1/repositories"},
		{http.MethodGet, "/v1/repositories/" + repoDID},
		{http.MethodPut, "/v1/repositories/" + repoDID + "/default-bookmark"},
		{http.MethodDelete, "/v1/repositories/" + repoDID},
		{http.MethodPost, "/v1/repositories/" + repoDID + "/restore"},
	}
	for index, want := range expected {
		got := requests[index]
		if got.method != want.method || got.path != want.path {
			t.Errorf("request %d = %s %s, want %s %s", index, got.method, got.path, want.method, want.path)
		}
	}
	if requests[0].body["repositoryId"] != repoDID ||
		requests[0].body["defaultBookmark"] != "main" {
		t.Errorf("create body = %#v", requests[0].body)
	}
	if requests[2].body["defaultBookmark"] != "trunk" {
		t.Errorf("default bookmark body = %#v", requests[2].body)
	}
}

func TestAshiDriverRejectsSourceImport(t *testing.T) {
	driver := NewAshiDriver(filepath.Join(t.TempDir(), "missing.sock"))
	err := driver.Create(context.Background(), CreateRequest{
		RepoDid: "did:plc:native",
		Source:  "https://example.com/repo",
	})
	if err == nil {
		t.Fatal("source import must fail before calling Ashi")
	}
}
