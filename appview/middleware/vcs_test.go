package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"tangled.org/core/appview/models"
	"tangled.org/core/repoident"
	xrpcerr "tangled.org/core/xrpc/errors"
)

func TestGitRepositoryOnlyReturnsTypedNativeRejection(t *testing.T) {
	nextCalled := false
	handler := GitRepositoryOnly("repository search")(http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) {
			nextCalled = true
		},
	))
	request := httptest.NewRequest(http.MethodGet, "/search", nil)
	request = request.WithContext(context.WithValue(
		request.Context(),
		"repo",
		&models.Repo{VCS: repoident.VCSJujutsu},
	))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnprocessableEntity)
	}
	var problem xrpcerr.XrpcError
	if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if problem.Tag != "UnsupportedVCS" {
		t.Fatalf("error tag = %q, want UnsupportedVCS", problem.Tag)
	}
	if nextCalled {
		t.Fatal("Git-only handler was called for a native repository")
	}
}

func TestGitRepositoryOnlyPreservesLegacyGitDefault(t *testing.T) {
	nextCalled := false
	handler := GitRepositoryOnly("repository search")(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			nextCalled = true
			w.WriteHeader(http.StatusNoContent)
		},
	))
	request := httptest.NewRequest(http.MethodGet, "/search", nil)
	request = request.WithContext(context.WithValue(
		request.Context(),
		"repo",
		&models.Repo{},
	))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent || !nextCalled {
		t.Fatalf("status = %d, next called = %v", response.Code, nextCalled)
	}
}
