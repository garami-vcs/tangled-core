package db

import (
	"context"
	"path/filepath"
	"testing"

	"tangled.org/core/appview/models"
	"tangled.org/core/repoident"
)

func TestMakeReopenPreservesOrphanData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reopen.db")

	d, err := Make(context.Background(), path)
	if err != nil {
		t.Fatalf("first Make: %v", err)
	}

	repo := seedRepo(t, d, "did:plc:akshay", "ghost.example", "anemone", "anemone", "did:plc:anemone")
	notif := &models.Notification{
		RecipientDid: "did:plc:akshay",
		ActorDid:     "did:plc:boltless",
		Type:         models.NotificationTypeRepoStarred,
		EntityType:   "repo",
		EntityId:     repo.RepoAt().String(),
		RepoId:       &repo.Id,
	}
	if err := CreateNotification(d, notif); err != nil {
		t.Fatalf("CreateNotification: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	d2, err := Make(context.Background(), path)
	if err != nil {
		t.Fatalf("second Make: %v", err)
	}
	t.Cleanup(func() { d2.Close() })

	if got := countRows(t, d2, "select count(*) from repos where knot = ?", "ghost.example"); got != 1 {
		t.Errorf("orphan repo lost across reopen: got %d, want 1", got)
	}
	if got := countRows(t, d2, "select count(*) from notifications"); got != 1 {
		t.Errorf("notification lost across reopen: got %d, want 1", got)
	}
}

func TestRepoVCSRoundTripAndLegacyDefault(t *testing.T) {
	d, err := Make(context.Background(), filepath.Join(t.TempDir(), "vcs.db"))
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	tx, err := d.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	legacy := &models.Repo{
		Did:     "did:plc:owner",
		Name:    "legacy",
		Knot:    "knot.example",
		Rkey:    "legacy",
		RepoDid: "did:plc:legacy",
	}
	native := &models.Repo{
		Did:     "did:plc:owner",
		Name:    "native",
		Knot:    "knot.example",
		Rkey:    "native",
		RepoDid: "did:plc:native",
		VCS:     repoident.VCSJujutsu,
	}
	if err := AddRepo(tx, legacy); err != nil {
		t.Fatalf("AddRepo legacy: %v", err)
	}
	if err := AddRepo(tx, native); err != nil {
		t.Fatalf("AddRepo native: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	loadedLegacy, err := GetRepoByDid(d, legacy.RepoDid)
	if err != nil {
		t.Fatalf("GetRepoByDid legacy: %v", err)
	}
	if loadedLegacy.VCS != repoident.VCSGit {
		t.Fatalf("legacy VCS = %q, want git", loadedLegacy.VCS)
	}
	loadedNative, err := GetRepoByDid(d, native.RepoDid)
	if err != nil {
		t.Fatalf("GetRepoByDid native: %v", err)
	}
	if loadedNative.VCS != repoident.VCSJujutsu {
		t.Fatalf("native VCS = %q, want jj", loadedNative.VCS)
	}
}
