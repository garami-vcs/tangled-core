package repoident

import "testing"

func TestParseVCS_AbsentMeansGit(t *testing.T) {
	vcs, err := ParseVCS("")
	if err != nil {
		t.Fatalf("ParseVCS(\"\"): %v", err)
	}
	if vcs != VCSGit {
		t.Fatalf("ParseVCS(\"\") = %q, want git", vcs)
	}
}

func TestParseVCS_AcceptsJujutsu(t *testing.T) {
	vcs, err := ParseVCS("jj")
	if err != nil {
		t.Fatalf("ParseVCS(\"jj\"): %v", err)
	}
	if vcs != VCSJujutsu {
		t.Fatalf("ParseVCS(\"jj\") = %q, want jj", vcs)
	}
}

func TestParseVCS_RejectsUnknownValue(t *testing.T) {
	if _, err := ParseVCS("mercurial"); err == nil {
		t.Fatal("ParseVCS(\"mercurial\") err = nil, want error")
	}
}
