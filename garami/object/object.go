// Package object decodes and verifies Garami v1 native objects.
package object

import (
	"bytes"
	"crypto/subtle"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/blake2b"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
)

const (
	IDLength = blake2b.Size

	mebibyte          = 1024 * 1024
	symlinkSizeLimit  = 2 * mebibyte
	treeSizeLimit     = 4 * mebibyte
	commitSizeLimit   = mebibyte
	copySizeLimit     = mebibyte
	metadataPrefixLen = 8
)

var metadataPrefix = []byte{'G', 'O', 'B', 'J', 0, 0, 0, 1}

// ID is a validated typed Garami object identifier.
type ID struct {
	Kind   garamiv1.ObjectKind
	Digest [IDLength]byte
}

// ParseID validates a wire object identifier.
func ParseID(wire *garamiv1.ObjectId) (ID, error) {
	if wire == nil {
		return ID{}, fmt.Errorf("object ID is required")
	}
	if !validKind(wire.Kind) {
		return ID{}, fmt.Errorf("invalid object kind %s", wire.Kind)
	}
	if len(wire.Digest) != IDLength {
		return ID{}, fmt.Errorf("object digest must be %d bytes, got %d", IDLength, len(wire.Digest))
	}
	var digest [IDLength]byte
	copy(digest[:], wire.Digest)
	return ID{Kind: wire.Kind, Digest: digest}, nil
}

// Wire returns a fresh protobuf representation of the identifier.
func (id ID) Wire() *garamiv1.ObjectId {
	return &garamiv1.ObjectId{
		Kind:   id.Kind,
		Digest: append([]byte(nil), id.Digest[:]...),
	}
}

// Key returns a cache key which keeps the object kind distinct from its digest.
func (id ID) Key() string {
	return fmt.Sprintf("%d-%x", id.Kind, id.Digest)
}

// Verified is a decoded object whose semantic identifier matches its expected typed ID.
//
// Files remain on disk and are not loaded into memory.
type Verified struct {
	ID      ID
	Path    string
	Size    int64
	Symlink string
	Tree    *garamiv1.Tree
	Commit  *garamiv1.Commit
	Copy    *garamiv1.CopyHistory
}

// VerifyPath decodes and semantically verifies one object assembled in temporary storage.
func VerifyPath(path string, expected ID) (*Verified, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open object: %w", err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat object: %w", err)
	}
	verified := &Verified{ID: expected, Path: path, Size: info.Size()}

	if expected.Kind == garamiv1.ObjectKind_OBJECT_KIND_FILE {
		digest, err := rawDigest(file)
		if err != nil {
			return nil, err
		}
		if !digestMatches(digest, expected.Digest) {
			return nil, fmt.Errorf("file semantic digest does not match expected object ID")
		}
		return verified, nil
	}

	limit, err := encodedSizeLimit(expected.Kind)
	if err != nil {
		return nil, err
	}
	if info.Size() > int64(limit) {
		return nil, fmt.Errorf("%s object is %d bytes, limit is %d", expected.Kind, info.Size(), limit)
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read object: %w", err)
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s object exceeds %d-byte limit", expected.Kind, limit)
	}

	if expected.Kind == garamiv1.ObjectKind_OBJECT_KIND_SYMLINK {
		if !utf8.Valid(data) {
			return nil, fmt.Errorf("symlink target is not valid UTF-8")
		}
		digest := blake2b.Sum512(data)
		if !digestMatches(digest, expected.Digest) {
			return nil, fmt.Errorf("symlink semantic digest does not match expected object ID")
		}
		verified.Symlink = string(data)
		return verified, nil
	}

	message, err := decodeStructured(expected.Kind, data)
	if err != nil {
		return nil, err
	}
	digest, err := semanticDigest(expected.Kind, message)
	if err != nil {
		return nil, fmt.Errorf("hash %s object: %w", expected.Kind, err)
	}
	if !digestMatches(digest, expected.Digest) {
		return nil, fmt.Errorf("%s semantic digest does not match expected object ID", expected.Kind)
	}

	switch message := message.(type) {
	case *garamiv1.Tree:
		verified.Tree = message
	case *garamiv1.Commit:
		verified.Commit = message
	case *garamiv1.CopyHistory:
		verified.Copy = message
	}
	return verified, nil
}

func decodeStructured(kind garamiv1.ObjectKind, data []byte) (proto.Message, error) {
	if !bytes.HasPrefix(data, metadataPrefix) {
		return nil, fmt.Errorf("%s object has unsupported metadata version", kind)
	}
	payload := data[metadataPrefixLen:]
	var message proto.Message
	switch kind {
	case garamiv1.ObjectKind_OBJECT_KIND_TREE:
		message = &garamiv1.Tree{}
	case garamiv1.ObjectKind_OBJECT_KIND_COMMIT:
		message = &garamiv1.Commit{}
	case garamiv1.ObjectKind_OBJECT_KIND_COPY:
		message = &garamiv1.CopyHistory{}
	default:
		return nil, fmt.Errorf("object kind %s is not structured metadata", kind)
	}
	if err := (proto.UnmarshalOptions{DiscardUnknown: false}).Unmarshal(payload, message); err != nil {
		return nil, fmt.Errorf("decode %s metadata: %w", kind, err)
	}
	if err := rejectUnknownFields(message.ProtoReflect(), string(kind)); err != nil {
		return nil, err
	}
	if err := validateStructured(kind, message); err != nil {
		return nil, err
	}
	return message, nil
}

func validateStructured(kind garamiv1.ObjectKind, message proto.Message) error {
	switch kind {
	case garamiv1.ObjectKind_OBJECT_KIND_TREE:
		return validateTree(message.(*garamiv1.Tree))
	case garamiv1.ObjectKind_OBJECT_KIND_COMMIT:
		return validateCommit(message.(*garamiv1.Commit))
	case garamiv1.ObjectKind_OBJECT_KIND_COPY:
		return validateCopy(message.(*garamiv1.CopyHistory))
	default:
		return fmt.Errorf("object kind %s is not structured metadata", kind)
	}
}

func validateTree(tree *garamiv1.Tree) error {
	previous := ""
	for index, entry := range tree.Entries {
		if entry == nil {
			return fmt.Errorf("tree entry %d is missing", index)
		}
		if entry.Name == "" || strings.Contains(entry.Name, "/") {
			return fmt.Errorf("invalid tree entry name %q", entry.Name)
		}
		if index > 0 && entry.Name == previous {
			return fmt.Errorf("tree entry names must be unique")
		}
		if index > 0 && entry.Name < previous {
			return fmt.Errorf("tree entries must be strictly sorted")
		}
		previous = entry.Name
		state, err := blake2b.New512(nil)
		if err != nil {
			return err
		}
		if err := hashTreeValue(state, entry.Value); err != nil {
			return fmt.Errorf("tree entry %q: %w", entry.Name, err)
		}
	}
	return nil
}

func validateCommit(commit *garamiv1.Commit) error {
	state, err := blake2b.New512(nil)
	if err != nil {
		return err
	}
	if err := hashCommit(state, commit, true); err != nil {
		return err
	}

	treeTerms := len(commit.RootTree.Adds) + len(commit.RootTree.Removes)
	labelTerms := len(commit.ConflictLabels.Adds) + len(commit.ConflictLabels.Removes)
	if treeTerms == 1 {
		if labelTerms != 1 || commit.ConflictLabels.Adds[0] != "" {
			return fmt.Errorf("a resolved root tree must have one empty conflict label")
		}
	} else if treeTerms != labelTerms {
		return fmt.Errorf(
			"root-tree and conflict-label term counts differ (%d trees, %d labels)",
			treeTerms,
			labelTerms,
		)
	}

	if commit.SecureSignature != nil {
		unsigned, err := blake2b.New512(nil)
		if err != nil {
			return err
		}
		if err := hashCommit(unsigned, commit, false); err != nil {
			return err
		}
		if !bytes.Equal(commit.SecureSignature.Data, unsigned.Sum(nil)) {
			return fmt.Errorf("secure signature data does not match v1 signing bytes")
		}
	}
	return nil
}

func validateCopy(copyHistory *garamiv1.CopyHistory) error {
	state, err := blake2b.New512(nil)
	if err != nil {
		return err
	}
	return hashCopy(state, copyHistory)
}

func validateRepoPath(path string) error {
	if strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") || strings.Contains(path, "//") {
		return fmt.Errorf("invalid repository-relative path %q", path)
	}
	return nil
}

func rawDigest(reader io.Reader) ([blake2b.Size]byte, error) {
	state, err := blake2b.New512(nil)
	if err != nil {
		return [blake2b.Size]byte{}, fmt.Errorf("create BLAKE2b-512 hasher: %w", err)
	}
	if _, err := io.Copy(state, reader); err != nil {
		return [blake2b.Size]byte{}, fmt.Errorf("hash raw object: %w", err)
	}
	var digest [blake2b.Size]byte
	copy(digest[:], state.Sum(nil))
	return digest, nil
}

func digestMatches(actual, expected [blake2b.Size]byte) bool {
	return subtle.ConstantTimeCompare(actual[:], expected[:]) == 1
}

func validKind(kind garamiv1.ObjectKind) bool {
	return kind >= garamiv1.ObjectKind_OBJECT_KIND_FILE &&
		kind <= garamiv1.ObjectKind_OBJECT_KIND_COPY
}

func encodedSizeLimit(kind garamiv1.ObjectKind) (int, error) {
	switch kind {
	case garamiv1.ObjectKind_OBJECT_KIND_SYMLINK:
		return symlinkSizeLimit, nil
	case garamiv1.ObjectKind_OBJECT_KIND_TREE:
		return treeSizeLimit, nil
	case garamiv1.ObjectKind_OBJECT_KIND_COMMIT:
		return commitSizeLimit, nil
	case garamiv1.ObjectKind_OBJECT_KIND_COPY:
		return copySizeLimit, nil
	default:
		return 0, fmt.Errorf("object kind %s has no encoded size limit", kind)
	}
}

func rejectUnknownFields(message protoreflect.Message, path string) error {
	if len(message.GetUnknown()) != 0 {
		return fmt.Errorf("%s contains unknown protobuf fields", path)
	}
	var nestedErr error
	message.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		switch {
		case field.IsList() && field.Message() != nil:
			list := value.List()
			for index := range list.Len() {
				if err := rejectUnknownFields(
					list.Get(index).Message(),
					fmt.Sprintf("%s.%s[%d]", path, field.Name(), index),
				); err != nil {
					nestedErr = err
					return false
				}
			}
		case field.Message() != nil:
			nestedErr = rejectUnknownFields(
				value.Message(),
				fmt.Sprintf("%s.%s", path, field.Name()),
			)
		}
		return nestedErr == nil
	})
	return nestedErr
}
