package xrpc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"tangled.org/core/knotserver/config"
	"tangled.org/core/knotserver/db"
	"tangled.org/core/repoident"
	xrpcerr "tangled.org/core/xrpc/errors"
)

func TestRepoTree_NativeRepositoryReturnsTypedUnsupportedVCS(t *testing.T) {
	database, err := db.Setup(t.Context(), ":memory:")
	if err != nil {
		t.Fatalf("db.Setup: %v", err)
	}
	repoDid := "did:plc:jjrepo"
	if err := database.StoreRepoKeyForVCS(
		repoDid,
		[]byte("key"),
		"did:plc:owner",
		"repo",
		repoident.VCSJujutsu,
	); err != nil {
		t.Fatalf("StoreRepoKeyForVCS: %v", err)
	}
	x := &Xrpc{
		Config: &config.Config{Server: config.Server{MaxResponseKB: 1}},
		Db:     database,
	}

	request := httptest.NewRequest(http.MethodGet, "/xrpc/sh.tangled.repo.tree?repo="+repoDid, nil)
	response := httptest.NewRecorder()
	x.RepoTree(response, request)

	var problem xrpcerr.XrpcError
	if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if problem.Tag != "UnsupportedVCS" {
		t.Fatalf("error tag = %q, want UnsupportedVCS", problem.Tag)
	}
}
