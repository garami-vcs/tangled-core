package knotserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/alecthomas/assert/v2"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/stretchr/testify/require"
	"tangled.org/core/knotserver/config"
	"tangled.org/core/knotserver/db"
	"tangled.org/core/rbac"
	"tangled.org/core/repoident"
	"tangled.org/core/xrpc/serviceauth"
)

func TestAshiServiceAuthAudienceIsPlainKnotDID(t *testing.T) {
	config := &config.Config{
		Server: config.Server{Hostname: "knot.example"},
	}

	require.Equal(t, "did:web:knot.example", ashiServiceAuthAudience(config))
}

const (
	appviewURL    = "https://tangled.org/"
	user          = "willdot.net"
	repoDID       = "did:plc:ixran6dpypl5lslliiqceshs"
	pushedBranch  = "feature-abc"
	defaultBranch = "main"
)

func TestCreatePullURL(t *testing.T) {

	tt := map[string]struct {
		repoName    string
		remote      string
		expectedURL string
	}{
		"not a fork": {
			repoName:    "knot-testing",
			remote:      "",
			expectedURL: "https://tangled.org/willdot.net/knot-testing/pulls/new?source=branch&sourceBranch=feature-abc&targetBranch=main",
		},
		"is fork": {
			repoName:    "knot-testing-fork",
			remote:      "https://knot1.tangled.sh/did:plc:dadhhalkfcq3gucaq25hjqon/knot-testing",
			expectedURL: "https://tangled.org/did:plc:dadhhalkfcq3gucaq25hjqon/knot-testing/pulls/new?fork=did%3Aplc%3Aixran6dpypl5lslliiqceshs&source=fork&sourceBranch=feature-abc&targetBranch=main",
		},
		"is fork on same knot": {
			repoName:    "knot-testing-fork",
			remote:      "file:///home/git/repositories/did:plc:ixran6dpypl5lslliiqceshs",
			expectedURL: "https://tangled.org/did:plc:dadhhalkfcq3gucaq25hjqon/knot-testing/pulls/new?fork=did%3Aplc%3Aixran6dpypl5lslliiqceshs&source=fork&sourceBranch=feature-abc&targetBranch=main",
		},
	}

	for name, tc := range tt {
		t.Run(name, func(t *testing.T) {
			database, err := db.Setup(t.Context(), ":memory:")
			require.NoError(t, err)
			err = database.StoreRepoKey("did:plc:ixran6dpypl5lslliiqceshs", []byte{}, "did:plc:dadhhalkfcq3gucaq25hjqon", "knot-testing")
			require.NoError(t, err)

			h := InternalHandle{
				db: database,
			}
			res, err := h.createPullURL(appviewURL, tc.remote, user, repoDID, tc.repoName, pushedBranch, defaultBranch)
			require.NoError(t, err)

			assert.Equal(t, tc.expectedURL, res)
		})
	}
}

func TestAuthorizeAshiPushUsesAuthenticatedActorAndCurrentRBAC(t *testing.T) {
	database, err := db.Setup(t.Context(), ":memory:")
	require.NoError(t, err)
	repoDID := "did:plc:native"
	actorDID := "did:plc:actor"
	require.NoError(t, database.StoreRepoKeyForVCS(
		repoDID,
		[]byte("key"),
		actorDID,
		"native",
		repoident.VCSJujutsu,
	))

	enforcer, err := rbac.NewEnforcer(filepath.Join(t.TempDir(), "rbac.db"))
	require.NoError(t, err)
	require.NoError(t, enforcer.AddKnot(rbac.ThisServer))
	require.NoError(t, enforcer.AddRepo(actorDID, rbac.ThisServer, repoDID))
	handler := InternalHandle{db: database, e: enforcer}

	body, err := json.Marshal(ashiAuthorizationRequest{RepositoryID: repoDID})
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/ashi/authorize", bytes.NewReader(body))
	request = request.WithContext(context.WithValue(
		request.Context(),
		serviceauth.ActorDid,
		syntax.DID(actorDID),
	))
	response := httptest.NewRecorder()
	handler.AuthorizeAshiPush(response, request)

	require.Equal(t, http.StatusOK, response.Code)
	var authorization ashiAuthorizationResponse
	require.NoError(t, json.NewDecoder(response.Body).Decode(&authorization))
	require.Equal(t, actorDID, authorization.ActorDID)

	require.NoError(t, enforcer.RemoveRepo(actorDID, rbac.ThisServer, repoDID))
	deniedRequest := httptest.NewRequest(
		http.MethodPost,
		"/ashi/authorize",
		bytes.NewReader(body),
	)
	deniedRequest = deniedRequest.WithContext(context.WithValue(
		deniedRequest.Context(),
		serviceauth.ActorDid,
		syntax.DID(actorDID),
	))
	deniedResponse := httptest.NewRecorder()
	handler.AuthorizeAshiPush(deniedResponse, deniedRequest)
	require.Equal(t, http.StatusForbidden, deniedResponse.Code)
}
