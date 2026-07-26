package browser

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/blake2b"
	"tangled.org/core/garami/client"
	"tangled.org/core/garami/object"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
)

func TestBrowseFollowsOnlyPublishedCommitAndPathDependencies(t *testing.T) {
	fileBody := []byte("#!/bin/sh\nprintf native\n")
	fileDigest := blake2b.Sum512(fileBody)
	fileID := object.ID{Kind: garamiv1.ObjectKind_OBJECT_KIND_FILE, Digest: fileDigest}
	filePath := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(filePath, fileBody, 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	treeID := testID(garamiv1.ObjectKind_OBJECT_KIND_TREE, 2)
	commitID := testID(garamiv1.ObjectKind_OBJECT_KIND_COMMIT, 3)
	fetcher := &fakeFetcher{objects: map[string]*object.Verified{
		commitID.Key(): {
			ID: commitID,
			Commit: &garamiv1.Commit{
				RootTree:    &garamiv1.ObjectIdMerge{Adds: []*garamiv1.ObjectId{treeID.Wire()}},
				ChangeId:    []byte("0123456789abcdef"),
				Description: "Native commit\n\nbody",
				Author: &garamiv1.Signature{
					Name:  "Alice",
					Email: "alice@example.com",
					Timestamp: &garamiv1.Timestamp{
						MillisSinceEpoch: 1_700_000_000_000,
						TzOffsetMinutes:  60,
					},
				},
				ConflictLabels: &garamiv1.StringMerge{Adds: []string{""}},
			},
		},
		treeID.Key(): {
			ID: treeID,
			Tree: &garamiv1.Tree{Entries: []*garamiv1.TreeEntry{{
				Name: "run.sh",
				Value: &garamiv1.TreeValue{
					Value: &garamiv1.TreeValue_File{File: &garamiv1.FileValue{
						Id:         fileID.Wire(),
						Executable: true,
					}},
				},
			}}},
		},
		fileID.Key(): {
			ID:   fileID,
			Path: filePath,
			Size: int64(len(fileBody)),
		},
	}}
	reader := New(fetcher)
	selected := selectedRef(commitID)

	root, err := reader.Browse(selected, "")
	if err != nil {
		t.Fatalf("Browse root: %v", err)
	}
	if root.Kind != ViewDirectory || len(root.Entries) != 1 {
		t.Fatalf("root = %+v, want one directory entry", root)
	}
	if !root.Entries[0].Executable || root.Entries[0].Path != "run.sh" {
		t.Fatalf("entry = %+v, want executable run.sh", root.Entries[0])
	}
	file, err := reader.Browse(selected, "run.sh")
	if err != nil {
		t.Fatalf("Browse file: %v", err)
	}
	if file.Kind != ViewFile || file.File == nil || !file.File.Executable {
		t.Fatalf("file = %+v, want executable regular file", file)
	}
	display, err := file.File.Display(1024)
	if err != nil {
		t.Fatalf("Display: %v", err)
	}
	if string(display.Bytes) != string(fileBody) {
		t.Fatalf("display = %q, want %q", display.Bytes, fileBody)
	}
	if fetcher.calls[commitID.Key()] != 1 {
		t.Fatalf("selected commit fetched %d times, want once", fetcher.calls[commitID.Key()])
	}
}

func TestBrowseRepresentsConflictsAndOpaqueSubmodules(t *testing.T) {
	first := testID(garamiv1.ObjectKind_OBJECT_KIND_COMMIT, 1)
	second := testID(garamiv1.ObjectKind_OBJECT_KIND_COMMIT, 2)
	conflicted := selectedRef(first)
	conflicted.CommitIDs = append(conflicted.CommitIDs, second)
	conflicted.Conflict = true
	conflicted.Ref.Target.Terms = append(conflicted.Ref.Target.Terms, &garamiv1.RefTerm{
		Value: &garamiv1.RefTerm_CommitId{CommitId: second.Digest[:]},
	})
	reader := New(&fakeFetcher{})
	view, err := reader.Browse(conflicted, "")
	if err != nil {
		t.Fatalf("Browse conflict: %v", err)
	}
	if view.Kind != ViewConflict || view.Conflict.Level != "bookmark" {
		t.Fatalf("view = %+v, want bookmark conflict", view)
	}

	treeID := testID(garamiv1.ObjectKind_OBJECT_KIND_TREE, 4)
	commitID := testID(garamiv1.ObjectKind_OBJECT_KIND_COMMIT, 5)
	fetcher := &fakeFetcher{objects: map[string]*object.Verified{
		commitID.Key(): {
			ID: commitID,
			Commit: &garamiv1.Commit{
				RootTree:       &garamiv1.ObjectIdMerge{Adds: []*garamiv1.ObjectId{treeID.Wire()}},
				ConflictLabels: &garamiv1.StringMerge{Adds: []string{""}},
			},
		},
		treeID.Key(): {
			ID: treeID,
			Tree: &garamiv1.Tree{Entries: []*garamiv1.TreeEntry{{
				Name: "vendor",
				Value: &garamiv1.TreeValue{
					Value: &garamiv1.TreeValue_GitSubmodule{
						GitSubmodule: []byte{0xde, 0xad},
					},
				},
			}}},
		},
	}}
	view, err = New(fetcher).Browse(selectedRef(commitID), "vendor")
	if err != nil {
		t.Fatalf("Browse submodule: %v", err)
	}
	if view.Kind != ViewSubmodule || len(view.SubmoduleID) != 2 {
		t.Fatalf("view = %+v, want opaque submodule", view)
	}
}

func TestBrowseRejectsNonCanonicalPathBeforeFetching(t *testing.T) {
	fetcher := &fakeFetcher{}
	if _, err := New(fetcher).Browse(selectedRef(testID(
		garamiv1.ObjectKind_OBJECT_KIND_COMMIT,
		1,
	)), "../secret"); err == nil {
		t.Fatal("Browse accepted parent traversal")
	}
	if len(fetcher.calls) != 0 {
		t.Fatalf("fetch calls = %v, want none", fetcher.calls)
	}
}

func TestRegularFileDisplayFailsClosedForBinaryAndLargeFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "binary")
	if err := os.WriteFile(path, []byte{0, 1, 2}, 0o600); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	file := RegularFile{Size: 3, verified: &object.Verified{Path: path}}
	display, err := file.Display(3)
	if err != nil {
		t.Fatalf("Display binary: %v", err)
	}
	if !display.Binary || len(display.Bytes) != 0 {
		t.Fatalf("display = %+v, want binary without inline bytes", display)
	}
	display, err = file.Display(2)
	if err != nil {
		t.Fatalf("Display large: %v", err)
	}
	if !display.TooLarge {
		t.Fatalf("display = %+v, want too large", display)
	}
}

type fakeFetcher struct {
	objects map[string]*object.Verified
	calls   map[string]int
}

func (fetcher *fakeFetcher) FetchObject(id object.ID) (*object.Verified, error) {
	if fetcher.calls == nil {
		fetcher.calls = make(map[string]int)
	}
	fetcher.calls[id.Key()]++
	return fetcher.objects[id.Key()], nil
}

func selectedRef(id object.ID) client.SelectedRef {
	return client.SelectedRef{
		Ref: &garamiv1.Ref{
			Kind: garamiv1.RefKind_REF_KIND_BOOKMARK,
			Name: "main",
			Target: &garamiv1.RefTarget{Terms: []*garamiv1.RefTerm{{
				Value: &garamiv1.RefTerm_CommitId{CommitId: id.Digest[:]},
			}}},
		},
		CommitIDs: []object.ID{id},
	}
}

func testID(kind garamiv1.ObjectKind, value byte) object.ID {
	var digest [object.IDLength]byte
	for index := range digest {
		digest[index] = value
	}
	return object.ID{Kind: kind, Digest: digest}
}
