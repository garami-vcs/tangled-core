package repoident

import "fmt"

type VCS string

const (
	VCSGit     VCS = "git"
	VCSJujutsu VCS = "jj"
)

// ParseVCS treats an absent record value as Git for compatibility with all
// sh.tangled.repo records created before native Jujutsu hosting.
func ParseVCS(value string) (VCS, error) {
	switch value {
	case "", string(VCSGit):
		return VCSGit, nil
	case string(VCSJujutsu):
		return VCSJujutsu, nil
	default:
		return "", fmt.Errorf("unsupported repository VCS %q", value)
	}
}

func (v VCS) String() string {
	if v == "" {
		return string(VCSGit)
	}
	return string(v)
}
