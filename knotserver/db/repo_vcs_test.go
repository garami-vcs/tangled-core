package db

import (
	"testing"

	"tangled.org/core/repoident"
)

func TestStoreRepoKey_LegacyCallDefaultsToGit(t *testing.T) {
	database, err := Setup(t.Context(), ":memory:")
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if err := database.StoreRepoKey("did:plc:gitrepo", []byte("key"), "did:plc:owner", "repo"); err != nil {
		t.Fatalf("StoreRepoKey: %v", err)
	}

	vcs, err := database.GetRepoVCS("did:plc:gitrepo")
	if err != nil {
		t.Fatalf("GetRepoVCS: %v", err)
	}
	if vcs != repoident.VCSGit {
		t.Fatalf("GetRepoVCS = %q, want git", vcs)
	}
}

func TestStoreRepoKeyForVCS_PreservesJujutsu(t *testing.T) {
	database, err := Setup(t.Context(), ":memory:")
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if err := database.StoreRepoKeyForVCS(
		"did:plc:jjrepo",
		[]byte("key"),
		"did:plc:owner",
		"repo",
		repoident.VCSJujutsu,
	); err != nil {
		t.Fatalf("StoreRepoKeyForVCS: %v", err)
	}

	vcs, err := database.GetRepoVCS("did:plc:jjrepo")
	if err != nil {
		t.Fatalf("GetRepoVCS: %v", err)
	}
	if vcs != repoident.VCSJujutsu {
		t.Fatalf("GetRepoVCS = %q, want jj", vcs)
	}

	if err := database.MarkRepoQuarantined("did:plc:jjrepo"); err != nil {
		t.Fatalf("MarkRepoQuarantined: %v", err)
	}
	quarantined, err := database.RepoIsQuarantined("did:plc:jjrepo")
	if err != nil {
		t.Fatalf("RepoIsQuarantined: %v", err)
	}
	if !quarantined {
		t.Fatal("RepoIsQuarantined = false, want true")
	}
	if err := database.ClearRepoQuarantine("did:plc:jjrepo"); err != nil {
		t.Fatalf("ClearRepoQuarantine: %v", err)
	}
	quarantined, err = database.RepoIsQuarantined("did:plc:jjrepo")
	if err != nil {
		t.Fatalf("RepoIsQuarantined after clear: %v", err)
	}
	if quarantined {
		t.Fatal("RepoIsQuarantined after clear = true, want false")
	}
}
