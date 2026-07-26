package repohost

import (
	"context"
	"errors"
	"os"

	"tangled.org/core/knotserver/config"
	"tangled.org/core/knotserver/git"
	"tangled.org/core/knotserver/sandbox"
)

type GitDriver struct {
	config  *config.Config
	sandbox sandbox.Backend
}

func NewGitDriver(config *config.Config, sandbox sandbox.Backend) *GitDriver {
	return &GitDriver{config: config, sandbox: sandbox}
}

func (d *GitDriver) Create(_ context.Context, request CreateRequest) error {
	if request.Source != "" {
		return git.ForkWithSandbox(request.Path, request.Source, d.config, d.sandbox)
	}
	return git.InitBare(request.Path, request.DefaultBookmark)
}

func (d *GitDriver) Inspect(_ context.Context, _ string, repoPath string) error {
	info, err := os.Stat(repoPath)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("Git repository path is not a directory")
	}
	return nil
}

func (d *GitDriver) SetDefaultBookmark(
	_ context.Context,
	_ string,
	repoPath string,
	defaultBookmark string,
) error {
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return err
	}
	return repo.SetDefaultBranch(defaultBookmark)
}

func (d *GitDriver) Delete(_ context.Context, _ string, repoPath string) error {
	return os.RemoveAll(repoPath)
}

func (d *GitDriver) Restore(_ context.Context, _, _ string) error {
	return ErrUnsupported
}
