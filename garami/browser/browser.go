// Package browser resolves web views from a published Garami bookmark.
//
// Its public API accepts only an advertised SelectedRef and repository-relative paths. Object IDs
// are discovered from verified commits and trees, never accepted as browser authority.
package browser

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"tangled.org/core/garami/client"
	"tangled.org/core/garami/object"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
)

const (
	DefaultHistoryLimit = 50
	MaximumHistoryLimit = 200
)

// ObjectFetcher is implemented by one state-pinned selective-fetch session.
type ObjectFetcher interface {
	FetchObject(object.ID) (*object.Verified, error)
}

// Reader follows verified dependencies from one selected published ref.
type Reader struct {
	fetcher ObjectFetcher
	objects map[string]*object.Verified
}

// New creates a path-scoped native repository reader.
func New(fetcher ObjectFetcher) *Reader {
	return &Reader{
		fetcher: fetcher,
		objects: make(map[string]*object.Verified),
	}
}

// ViewKind describes the resolved path without exposing its object ID as navigation authority.
type ViewKind string

const (
	ViewDirectory ViewKind = "directory"
	ViewFile      ViewKind = "file"
	ViewSymlink   ViewKind = "symlink"
	ViewSubmodule ViewKind = "submodule"
	ViewConflict  ViewKind = "conflict"
	ViewAbsent    ViewKind = "absent"
)

// EntryKind describes one verified directory entry.
type EntryKind string

const (
	EntryDirectory EntryKind = "directory"
	EntryFile      EntryKind = "file"
	EntrySymlink   EntryKind = "symlink"
	EntrySubmodule EntryKind = "submodule"
)

// View is a path result rooted at one explicitly selected published bookmark.
type View struct {
	Bookmark      string
	Path          string
	Kind          ViewKind
	Head          CommitSummary
	Entries       []Entry
	File          *RegularFile
	SymlinkTarget string
	SubmoduleID   []byte
	Conflict      *Conflict
}

// Entry is one child of a verified tree.
type Entry struct {
	Name       string
	Path       string
	Kind       EntryKind
	Executable bool
}

// Conflict reports a published ref or root-tree merge that cannot be rendered as one tree.
type Conflict struct {
	Level  string
	Labels []string
	Terms  int
}

// RegularFile is a verified file object plus tree metadata.
type RegularFile struct {
	Size       int64
	Executable bool
	verified   *object.Verified
}

// Open opens the verified regular file for download.
func (file RegularFile) Open() (*os.File, error) {
	if file.verified == nil {
		return nil, fmt.Errorf("verified file is unavailable")
	}
	return os.Open(file.verified.Path)
}

// DisplayResult is a bounded regular-file rendering decision.
type DisplayResult struct {
	Bytes    []byte
	TooLarge bool
	Binary   bool
}

// Display reads at most maximum bytes for a text view. Binary and oversized files remain
// downloadable but are not returned as page content.
func (file RegularFile) Display(maximum int64) (DisplayResult, error) {
	if maximum < 0 {
		return DisplayResult{}, fmt.Errorf("display byte limit cannot be negative")
	}
	if file.Size > maximum {
		return DisplayResult{TooLarge: true}, nil
	}
	reader, err := file.Open()
	if err != nil {
		return DisplayResult{}, fmt.Errorf("open verified file: %w", err)
	}
	defer reader.Close()
	body, err := io.ReadAll(io.LimitReader(reader, maximum+1))
	if err != nil {
		return DisplayResult{}, fmt.Errorf("read verified file: %w", err)
	}
	if int64(len(body)) > maximum {
		return DisplayResult{TooLarge: true}, nil
	}
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return DisplayResult{Binary: true}, nil
	}
	return DisplayResult{Bytes: body}, nil
}

// CommitSummary contains the fields needed for a bounded, navigable native commit log.
type CommitSummary struct {
	ID          string
	ChangeID    string
	Description string
	AuthorName  string
	AuthorEmail string
	AuthoredAt  time.Time
	Parents     int
}

// Browse resolves a repository-relative path from one selected published bookmark.
func (reader *Reader) Browse(selected client.SelectedRef, requestedPath string) (*View, error) {
	components, cleanPath, err := pathComponents(requestedPath)
	if err != nil {
		return nil, err
	}
	view := &View{Bookmark: selected.Ref.GetName(), Path: cleanPath}
	if selected.Absent {
		view.Kind = ViewAbsent
		return view, nil
	}
	if selected.Conflict || len(selected.CommitIDs) != 1 {
		view.Kind = ViewConflict
		view.Conflict = &Conflict{Level: "bookmark", Terms: len(selected.Ref.Target.Terms)}
		return view, nil
	}

	commitObject, err := reader.fetch(selected.CommitIDs[0])
	if err != nil {
		return nil, fmt.Errorf("fetch selected commit: %w", err)
	}
	if commitObject.Commit == nil {
		return nil, fmt.Errorf("selected commit decoded as the wrong object kind")
	}
	view.Head = summarizeCommit(selected.CommitIDs[0], commitObject.Commit)

	root := commitObject.Commit.RootTree
	if root == nil || len(root.Adds) != len(root.Removes)+1 {
		return nil, fmt.Errorf("selected commit has an invalid root-tree merge")
	}
	if len(root.Adds)+len(root.Removes) != 1 {
		view.Kind = ViewConflict
		view.Conflict = &Conflict{
			Level:  "tree",
			Labels: mergeLabels(commitObject.Commit.ConflictLabels),
			Terms:  len(root.Adds) + len(root.Removes),
		}
		return view, nil
	}
	currentID, err := object.ParseID(root.Adds[0])
	if err != nil {
		return nil, fmt.Errorf("parse selected root tree: %w", err)
	}

	for index, component := range components {
		treeObject, err := reader.fetch(currentID)
		if err != nil {
			return nil, fmt.Errorf("fetch tree for %q: %w", component, err)
		}
		if treeObject.Tree == nil {
			return nil, fmt.Errorf("path parent decoded as the wrong object kind")
		}
		entry := findEntry(treeObject.Tree, component)
		if entry == nil {
			return nil, os.ErrNotExist
		}
		last := index == len(components)-1
		switch value := entry.Value.Value.(type) {
		case *garamiv1.TreeValue_TreeId:
			currentID, err = object.ParseID(value.TreeId)
			if err != nil {
				return nil, fmt.Errorf("parse child tree: %w", err)
			}
			if !last {
				continue
			}
		case *garamiv1.TreeValue_File:
			if !last {
				return nil, os.ErrNotExist
			}
			return reader.fileView(view, value.File)
		case *garamiv1.TreeValue_SymlinkId:
			if !last {
				return nil, os.ErrNotExist
			}
			return reader.symlinkView(view, value.SymlinkId)
		case *garamiv1.TreeValue_GitSubmodule:
			if !last {
				return nil, os.ErrNotExist
			}
			view.Kind = ViewSubmodule
			view.SubmoduleID = append([]byte(nil), value.GitSubmodule...)
			return view, nil
		default:
			return nil, fmt.Errorf("path entry has an unsupported tree value")
		}
	}

	treeObject, err := reader.fetch(currentID)
	if err != nil {
		return nil, fmt.Errorf("fetch directory tree: %w", err)
	}
	if treeObject.Tree == nil {
		return nil, fmt.Errorf("directory decoded as the wrong object kind")
	}
	view.Kind = ViewDirectory
	view.Entries, err = directoryEntries(cleanPath, treeObject.Tree)
	if err != nil {
		return nil, err
	}
	return view, nil
}

// History follows commit parents from the selected published bookmark up to a strict local limit.
func (reader *Reader) History(
	selected client.SelectedRef,
	limit int,
) ([]CommitSummary, error) {
	if limit <= 0 {
		limit = DefaultHistoryLimit
	}
	if limit > MaximumHistoryLimit {
		return nil, fmt.Errorf("native history limit cannot exceed %d", MaximumHistoryLimit)
	}
	if selected.Absent || selected.Conflict || len(selected.CommitIDs) != 1 {
		return nil, nil
	}
	queue := []object.ID{selected.CommitIDs[0]}
	seen := make(map[string]struct{})
	result := make([]CommitSummary, 0, limit)
	for len(queue) > 0 && len(result) < limit {
		id := queue[0]
		queue = queue[1:]
		if _, ok := seen[id.Key()]; ok {
			continue
		}
		seen[id.Key()] = struct{}{}
		value, err := reader.fetch(id)
		if err != nil {
			return nil, fmt.Errorf("fetch history commit: %w", err)
		}
		if value.Commit == nil {
			return nil, fmt.Errorf("history dependency decoded as the wrong object kind")
		}
		result = append(result, summarizeCommit(id, value.Commit))
		for _, digest := range value.Commit.Parents {
			parent, err := commitID(digest)
			if err != nil {
				return nil, err
			}
			queue = append(queue, parent)
		}
	}
	return result, nil
}

func (reader *Reader) fetch(id object.ID) (*object.Verified, error) {
	if value, ok := reader.objects[id.Key()]; ok {
		return value, nil
	}
	value, err := reader.fetcher.FetchObject(id)
	if err != nil {
		return nil, err
	}
	if value == nil || value.ID != id {
		return nil, fmt.Errorf("fetcher returned an object other than the requested typed ID")
	}
	reader.objects[id.Key()] = value
	return value, nil
}

func (reader *Reader) fileView(view *View, value *garamiv1.FileValue) (*View, error) {
	if value == nil {
		return nil, fmt.Errorf("file entry is missing metadata")
	}
	id, err := object.ParseID(value.Id)
	if err != nil {
		return nil, fmt.Errorf("parse file ID: %w", err)
	}
	verified, err := reader.fetch(id)
	if err != nil {
		return nil, fmt.Errorf("fetch file: %w", err)
	}
	if verified.Tree != nil || verified.Commit != nil || verified.Copy != nil {
		return nil, fmt.Errorf("file decoded as structured metadata")
	}
	view.Kind = ViewFile
	view.File = &RegularFile{
		Size:       verified.Size,
		Executable: value.Executable,
		verified:   verified,
	}
	return view, nil
}

func (reader *Reader) symlinkView(
	view *View,
	wireID *garamiv1.ObjectId,
) (*View, error) {
	id, err := object.ParseID(wireID)
	if err != nil {
		return nil, fmt.Errorf("parse symlink ID: %w", err)
	}
	verified, err := reader.fetch(id)
	if err != nil {
		return nil, fmt.Errorf("fetch symlink: %w", err)
	}
	view.Kind = ViewSymlink
	view.SymlinkTarget = verified.Symlink
	return view, nil
}

func directoryEntries(parent string, tree *garamiv1.Tree) ([]Entry, error) {
	entries := make([]Entry, 0, len(tree.Entries))
	for _, value := range tree.Entries {
		entry := Entry{Name: value.Name, Path: path.Join(parent, value.Name)}
		switch typed := value.Value.Value.(type) {
		case *garamiv1.TreeValue_TreeId:
			entry.Kind = EntryDirectory
		case *garamiv1.TreeValue_File:
			entry.Kind = EntryFile
			if typed.File == nil {
				return nil, fmt.Errorf("file entry %q is missing metadata", value.Name)
			}
			entry.Executable = typed.File.Executable
		case *garamiv1.TreeValue_SymlinkId:
			entry.Kind = EntrySymlink
		case *garamiv1.TreeValue_GitSubmodule:
			entry.Kind = EntrySubmodule
		default:
			return nil, fmt.Errorf("entry %q has an unsupported tree value", value.Name)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func findEntry(tree *garamiv1.Tree, name string) *garamiv1.TreeEntry {
	for _, entry := range tree.Entries {
		if entry.Name == name {
			return entry
		}
	}
	return nil
}

func pathComponents(requested string) ([]string, string, error) {
	if requested == "" {
		return nil, "", nil
	}
	if strings.HasPrefix(requested, "/") || strings.HasSuffix(requested, "/") {
		return nil, "", fmt.Errorf("repository path must be relative and canonical")
	}
	components := strings.Split(requested, "/")
	for _, component := range components {
		if component == "" || component == "." || component == ".." {
			return nil, "", fmt.Errorf("repository path contains an invalid component")
		}
	}
	clean := path.Join(components...)
	if clean != requested {
		return nil, "", fmt.Errorf("repository path must be canonical")
	}
	return components, clean, nil
}

func commitID(digest []byte) (object.ID, error) {
	return object.ParseID(&garamiv1.ObjectId{
		Kind:   garamiv1.ObjectKind_OBJECT_KIND_COMMIT,
		Digest: digest,
	})
}

func summarizeCommit(id object.ID, commit *garamiv1.Commit) CommitSummary {
	summary := CommitSummary{
		ID:          fmt.Sprintf("%x", id.Digest),
		ChangeID:    fmt.Sprintf("%x", commit.ChangeId),
		Description: firstLine(commit.Description),
		Parents:     len(commit.Parents),
	}
	if commit.Author != nil {
		summary.AuthorName = commit.Author.Name
		summary.AuthorEmail = commit.Author.Email
		if commit.Author.Timestamp != nil {
			offset := int(commit.Author.Timestamp.TzOffsetMinutes) * 60
			location := time.FixedZone("", offset)
			summary.AuthoredAt = time.UnixMilli(
				commit.Author.Timestamp.MillisSinceEpoch,
			).In(location)
		}
	}
	return summary
}

func firstLine(description string) string {
	line, _, _ := strings.Cut(description, "\n")
	return line
}

func mergeLabels(labels *garamiv1.StringMerge) []string {
	if labels == nil {
		return nil
	}
	result := make([]string, 0, len(labels.Adds)+len(labels.Removes))
	for index, add := range labels.Adds {
		result = append(result, add)
		if index < len(labels.Removes) {
			result = append(result, labels.Removes[index])
		}
	}
	return result
}
