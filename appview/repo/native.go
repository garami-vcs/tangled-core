package repo

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"tangled.org/core/appview/models"
	"tangled.org/core/appview/pages"
	garamibrowser "tangled.org/core/garami/browser"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
)

func (rp *Repo) nativeIndex(
	w http.ResponseWriter,
	r *http.Request,
	repository *models.Repo,
	bookmark string,
	repositoryPath string,
) {
	params := pages.RepoIndexParams{
		BaseParams: pages.BaseParamsFromContext(r.Context()),
		RepoInfo: rp.repoResolver.GetRepoInfo(
			r,
			rp.oauth.GetMultiAccountUser(r),
		),
	}
	if rp.nativeBrowser == nil {
		rp.logger.Error(
			"native repository browser is not configured",
			"err",
			rp.nativeBrowserError,
		)
		params.NativeUnavailable = true
		_ = rp.pages.RepoIndexPage(w, params)
		return
	}

	snapshot, err := rp.nativeBrowser.Read(
		r.Context(),
		repository.RepoDid,
		repository.Knot,
		bookmark,
		repositoryPath,
	)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			rp.pages.Error404(w)
			return
		}
		if strings.Contains(err.Error(), "too large to browse") {
			params.NativeTooLarge = true
		} else {
			rp.logger.Error(
				"failed to read native repository",
				"repo",
				repository.RepoDid,
				"err",
				err,
			)
			params.NativeUnavailable = true
		}
		_ = rp.pages.RepoIndexPage(w, params)
		return
	}

	for _, reference := range snapshot.Advertisement.Refs {
		if reference.Kind == garamiv1.RefKind_REF_KIND_BOOKMARK {
			params.NativeBookmarks = append(params.NativeBookmarks, reference.Name)
		}
	}
	params.NativeView = snapshot.View
	params.NativeHistory = snapshot.History
	params.NativeBreadCrumbs = nativeBreadCrumbs(
		params.RepoInfo.FullName(),
		snapshot.View.Bookmark,
		snapshot.View.Path,
	)
	if snapshot.View.File != nil {
		display, err := snapshot.View.File.Display(rp.config.NativeBrowser.DisplayBytes)
		if err != nil {
			rp.logger.Error("failed to render verified native file", "err", err)
			params.NativeUnavailable = true
		} else {
			params.NativeDisplay = &display
		}
	}
	if err := rp.pages.RepoIndexPage(w, params); err != nil {
		rp.logger.Error("failed to render native repository", "err", err)
	}
}

func nativeBreadCrumbs(fullName string, bookmark string, repositoryPath string) []pages.NativeBreadCrumb {
	rootURL := fmt.Sprintf("/%s/tree/%s", fullName, url.PathEscape(bookmark))
	crumbs := []pages.NativeBreadCrumb{{
		Name: fullName,
		URL:  rootURL,
	}}
	currentPath := ""
	for _, component := range strings.Split(repositoryPath, "/") {
		if component == "" {
			continue
		}
		if currentPath != "" {
			currentPath += "/"
		}
		currentPath += component
		crumbs = append(crumbs, pages.NativeBreadCrumb{
			Name: component,
			URL:  rootURL + "/" + url.PathEscape(currentPath),
		})
	}
	return crumbs
}

func (rp *Repo) nativeRaw(w http.ResponseWriter, r *http.Request, repository *models.Repo) {
	if rp.nativeBrowser == nil {
		http.Error(w, "native repository browsing is unavailable", http.StatusServiceUnavailable)
		return
	}
	bookmark, _ := url.PathUnescape(chi.URLParam(r, "ref"))
	repositoryPath, _ := url.PathUnescape(chi.URLParam(r, "*"))
	snapshot, err := rp.nativeBrowser.Read(
		r.Context(),
		repository.RepoDid,
		repository.Knot,
		bookmark,
		repositoryPath,
	)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		rp.logger.Error("failed to read raw native file", "err", err)
		http.Error(w, "native file is unavailable", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Cache-Control", "public, no-cache")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Query().Get("download") == "1" {
		filename := filepath.Base(repositoryPath)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filename))
	}
	switch snapshot.View.Kind {
	case garamibrowser.ViewFile:
		file, err := snapshot.View.File.Open()
		if err != nil {
			http.Error(w, "native file is unavailable", http.StatusServiceUnavailable)
			return
		}
		defer file.Close()
		var sniff [512]byte
		count, readErr := file.Read(sniff[:])
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			http.Error(w, "native file is unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", http.DetectContentType(sniff[:count]))
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			http.Error(w, "native file is unavailable", http.StatusServiceUnavailable)
			return
		}
		if _, err := io.Copy(w, file); err != nil {
			rp.logger.Warn("native raw response ended early", "err", err)
		}
	case garamibrowser.ViewSymlink:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, snapshot.View.SymlinkTarget)
	case garamibrowser.ViewSubmodule:
		http.Error(w, "opaque Git submodules cannot be downloaded", http.StatusUnprocessableEntity)
	case garamibrowser.ViewConflict:
		http.Error(w, "conflicted native paths cannot be downloaded", http.StatusConflict)
	default:
		http.Error(w, "native path is not a regular file or symlink", http.StatusBadRequest)
	}
}
