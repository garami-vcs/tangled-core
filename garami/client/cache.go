package client

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"tangled.org/core/garami/object"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
)

// DiskCache stores only objects verified inside a completed state-pinned fetch.
type DiskCache struct {
	root string
}

// NewDiskCache creates a state-scoped native object cache.
func NewDiskCache(root string) (*DiskCache, error) {
	if root == "" {
		return nil, fmt.Errorf("native object cache root is required")
	}
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("native object cache root must be absolute")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create native object cache: %w", err)
	}
	return &DiskCache{root: root}, nil
}

func (cache *DiskCache) stagingRoot() (string, error) {
	path := filepath.Join(cache.root, ".staging")
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", fmt.Errorf("create cache staging directory: %w", err)
	}
	return path, nil
}

func (cache *DiskCache) lookup(
	repositoryID string,
	stateID [object.IDLength]byte,
	id object.ID,
) (*object.Verified, bool) {
	path := cache.objectPath(repositoryID, stateID, id)
	verified, err := object.VerifyPath(path, id)
	if err != nil {
		return nil, false
	}
	return verified, true
}

func (cache *DiskCache) publish(
	repositoryID string,
	stateID [object.IDLength]byte,
	verified []*object.Verified,
) error {
	for _, value := range verified {
		target := cache.objectPath(repositoryID, stateID, value.ID)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return fmt.Errorf("create object cache directory: %w", err)
		}
		if err := os.Link(value.Path, target); err != nil {
			if !errors.Is(err, os.ErrExist) {
				return fmt.Errorf("publish verified object: %w", err)
			}
			cached, ok := cache.lookup(repositoryID, stateID, value.ID)
			if !ok {
				return fmt.Errorf("existing cached object failed verification")
			}
			value.Path = cached.Path
			continue
		}
		if err := os.Remove(value.Path); err != nil {
			return fmt.Errorf("remove staged object after publishing: %w", err)
		}
		value.Path = target
	}
	return nil
}

func (cache *DiskCache) objectPath(
	repositoryID string,
	stateID [object.IDLength]byte,
	id object.ID,
) string {
	repositoryKey := sha256.Sum256([]byte(repositoryID))
	return filepath.Join(
		cache.root,
		hex.EncodeToString(repositoryKey[:]),
		hex.EncodeToString(stateID[:]),
		objectKindName(id.Kind),
		hex.EncodeToString(id.Digest[:]),
	)
}

func objectKindName(kind garamiv1.ObjectKind) string {
	switch kind {
	case garamiv1.ObjectKind_OBJECT_KIND_FILE:
		return "file"
	case garamiv1.ObjectKind_OBJECT_KIND_SYMLINK:
		return "symlink"
	case garamiv1.ObjectKind_OBJECT_KIND_TREE:
		return "tree"
	case garamiv1.ObjectKind_OBJECT_KIND_COMMIT:
		return "commit"
	case garamiv1.ObjectKind_OBJECT_KIND_COPY:
		return "copy"
	default:
		return "invalid"
	}
}
