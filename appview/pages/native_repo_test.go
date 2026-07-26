package pages

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"

	"tangled.org/core/appview/config"
	"tangled.org/core/appview/pages/repoinfo"
	garamibrowser "tangled.org/core/garami/browser"
	"tangled.org/core/repoident"
)

func TestRepoActionsHideForkForJujutsu(t *testing.T) {
	p := newNativeTestPages()
	tmpl, err := p.rawParse("layouts/repobase")
	if err != nil {
		t.Fatalf("parse repo actions: %v", err)
	}

	var rendered bytes.Buffer
	err = tmpl.ExecuteTemplate(&rendered, "repoActions", RepoIndexParams{
		RepoInfo: repoinfo.RepoInfo{
			OwnerDid: "did:plc:owner",
			RepoDid:  "did:plc:repo",
			VCS:      repoident.VCSJujutsu,
		},
	})
	if err != nil {
		t.Fatalf("render repo actions: %v", err)
	}

	output := rendered.String()
	if strings.Contains(output, "/fork") {
		t.Fatalf("native repo actions expose a fork link:\n%s", output)
	}
	if !strings.Contains(output, "grid-cols-2") {
		t.Fatalf("native repo actions did not use the two-column layout:\n%s", output)
	}
}

func TestNativeGeneralSettingsHideGitOnlyControls(t *testing.T) {
	p := newNativeTestPages()
	tmpl, err := p.rawParse("repo/settings/general")
	if err != nil {
		t.Fatalf("parse native settings: %v", err)
	}
	var rendered bytes.Buffer
	err = tmpl.ExecuteTemplate(&rendered, "repoContent", RepoGeneralSettingsParams{
		RepoInfo: repoinfo.RepoInfo{
			OwnerDid:    "did:plc:owner",
			OwnerHandle: "owner.example",
			RepoDid:     "did:plc:repo",
			Name:        "native",
			VCS:         repoident.VCSJujutsu,
		},
		Tab: "general",
	})
	if err != nil {
		t.Fatalf("render native settings: %v", err)
	}

	output := rendered.String()
	for _, forbidden := range []string{
		"settings?tab=pipelines",
		"settings?tab=sites",
		"settings/branches/default",
		"Default branch",
	} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("native settings contain Git-only control %q", forbidden)
		}
	}
	if !strings.Contains(output, "settings?tab=access") {
		t.Fatal("native settings did not retain repository access controls")
	}
}

func TestNativeRepositoryRendersPublishedTreeAndHistory(t *testing.T) {
	p := newNativeTestPages()
	tmpl, err := p.rawParse("repo/native")
	if err != nil {
		t.Fatalf("parse native repository: %v", err)
	}
	var rendered bytes.Buffer
	err = tmpl.ExecuteTemplate(&rendered, "repoContent", RepoIndexParams{
		RepoInfo: repoinfo.RepoInfo{
			OwnerHandle: "owner.example",
			RepoDid:     "did:plc:repo",
			Name:        "native",
			Knot:        "knot.example",
			VCS:         repoident.VCSJujutsu,
		},
		NativeBookmarks: []string{"main", "release"},
		NativeView: &garamibrowser.View{
			Bookmark: "main",
			Kind:     garamibrowser.ViewDirectory,
			Head: garamibrowser.CommitSummary{
				ID:          strings.Repeat("a", 128),
				Description: "Publish native source",
				AuthorName:  "Alice",
			},
			Entries: []garamibrowser.Entry{{
				Name:       "run.sh",
				Path:       "run.sh",
				Kind:       garamibrowser.EntryFile,
				Executable: true,
			}},
		},
		NativeHistory: []garamibrowser.CommitSummary{{
			ID:          strings.Repeat("a", 128),
			ChangeID:    strings.Repeat("b", 32),
			Description: "Publish native source",
			AuthorName:  "Alice",
		}},
	})
	if err != nil {
		t.Fatalf("render native repository: %v", err)
	}

	output := rendered.String()
	for _, expected := range []string{
		"Published bookmark",
		"release",
		"run.sh",
		"executable",
		"Commits",
		"Published bookmarks",
		"Publish native source",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("native repository does not contain %q", expected)
		}
	}
	if strings.Contains(output, "Browser source browsing is temporarily unavailable") {
		t.Fatal("verified native tree rendered the unavailable placeholder")
	}
}

func TestNativeRepositoryRendersFileLikeGitBlob(t *testing.T) {
	p := newNativeTestPages()
	tmpl, err := p.rawParse("repo/native")
	if err != nil {
		t.Fatalf("parse native repository: %v", err)
	}
	var rendered bytes.Buffer
	err = tmpl.ExecuteTemplate(&rendered, "repoContent", RepoIndexParams{
		RepoInfo: repoinfo.RepoInfo{
			OwnerHandle: "owner.example",
			Name:        "native",
			VCS:         repoident.VCSJujutsu,
		},
		NativeBookmarks: []string{"main"},
		NativeBreadCrumbs: []NativeBreadCrumb{
			{Name: "owner.example/native", URL: "/owner.example/native/tree/main"},
			{Name: "src", URL: "/owner.example/native/tree/main/src"},
			{Name: "main.go", URL: "/owner.example/native/tree/main/src/main.go"},
		},
		NativeView: &garamibrowser.View{
			Bookmark: "main",
			Path:     "src/main.go",
			Kind:     garamibrowser.ViewFile,
			Head: garamibrowser.CommitSummary{
				ID:          strings.Repeat("a", 128),
				Description: "Add native source",
				AuthorName:  "Alice",
			},
			File: &garamibrowser.RegularFile{
				Size:       24,
				Executable: true,
			},
		},
		NativeDisplay: &garamibrowser.DisplayResult{
			Bytes: []byte("package main\n"),
		},
	})
	if err != nil {
		t.Fatalf("render native file: %v", err)
	}

	output := rendered.String()
	for _, expected := range []string{
		"owner.example/native",
		"src",
		"main.go",
		"24 bytes",
		"executable",
		"View raw",
		"Download",
		"package",
		"Add native source",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("native file does not contain %q", expected)
		}
	}
}

func newNativeTestPages() *Pages {
	return NewPages(
		&config.Config{},
		nil,
		nil,
		nil,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
}
