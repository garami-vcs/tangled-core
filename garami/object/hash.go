package object

import (
	"encoding/binary"
	"fmt"
	"hash"

	"golang.org/x/crypto/blake2b"
	"google.golang.org/protobuf/proto"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
)

func semanticDigest(kind garamiv1.ObjectKind, message proto.Message) ([blake2b.Size]byte, error) {
	state, err := blake2b.New512(nil)
	if err != nil {
		return [blake2b.Size]byte{}, fmt.Errorf("create BLAKE2b-512 hasher: %w", err)
	}

	switch kind {
	case garamiv1.ObjectKind_OBJECT_KIND_TREE:
		err = hashTree(state, message.(*garamiv1.Tree))
	case garamiv1.ObjectKind_OBJECT_KIND_COMMIT:
		err = hashCommit(state, message.(*garamiv1.Commit), true)
	case garamiv1.ObjectKind_OBJECT_KIND_COPY:
		err = hashCopy(state, message.(*garamiv1.CopyHistory))
	default:
		err = fmt.Errorf("object kind %s has no structured semantic hash", kind)
	}
	if err != nil {
		return [blake2b.Size]byte{}, err
	}

	var digest [blake2b.Size]byte
	copy(digest[:], state.Sum(nil))
	return digest, nil
}

func hashTree(state hash.Hash, tree *garamiv1.Tree) error {
	hashLength(state, len(tree.Entries))
	for _, entry := range tree.Entries {
		hashBytes(state, []byte(entry.Name))
		if err := hashTreeValue(state, entry.Value); err != nil {
			return fmt.Errorf("tree entry %q: %w", entry.Name, err)
		}
	}
	return nil
}

func hashTreeValue(state hash.Hash, value *garamiv1.TreeValue) error {
	if value == nil || value.Value == nil {
		return fmt.Errorf("missing tree value")
	}

	switch value := value.Value.(type) {
	case *garamiv1.TreeValue_File:
		hashUint32(state, 0)
		if value.File == nil || value.File.Id == nil {
			return fmt.Errorf("missing file ID")
		}
		if err := hashObjectID(state, value.File.Id, garamiv1.ObjectKind_OBJECT_KIND_FILE); err != nil {
			return err
		}
		hashBool(state, value.File.Executable)
		if len(value.File.CopyId) != 0 && len(value.File.CopyId) != blake2b.Size {
			return fmt.Errorf("copy ID must be empty or %d bytes", blake2b.Size)
		}
		hashBytes(state, value.File.CopyId)
	case *garamiv1.TreeValue_SymlinkId:
		hashUint32(state, 1)
		return hashObjectID(
			state,
			value.SymlinkId,
			garamiv1.ObjectKind_OBJECT_KIND_SYMLINK,
		)
	case *garamiv1.TreeValue_TreeId:
		hashUint32(state, 2)
		return hashObjectID(state, value.TreeId, garamiv1.ObjectKind_OBJECT_KIND_TREE)
	case *garamiv1.TreeValue_GitSubmodule:
		hashUint32(state, 3)
		hashBytes(state, value.GitSubmodule)
	default:
		return fmt.Errorf("unknown tree value %T", value)
	}
	return nil
}

func hashCommit(state hash.Hash, commit *garamiv1.Commit, includeSecureSignature bool) error {
	if err := hashDigestSequence(state, commit.Parents, "parent commit"); err != nil {
		return err
	}
	if err := hashDigestSequence(state, commit.PredecessorIds, "predecessor commit"); err != nil {
		return err
	}
	if err := hashObjectMerge(state, commit.RootTree); err != nil {
		return fmt.Errorf("root tree: %w", err)
	}
	if err := hashStringMerge(state, commit.ConflictLabels); err != nil {
		return fmt.Errorf("conflict labels: %w", err)
	}
	if len(commit.ChangeId) != 16 {
		return fmt.Errorf("change ID must be 16 bytes, got %d", len(commit.ChangeId))
	}
	hashBytes(state, commit.ChangeId)
	hashBytes(state, []byte(commit.Description))
	if err := hashSignature(state, commit.Author, "author"); err != nil {
		return err
	}
	if err := hashSignature(state, commit.Committer, "committer"); err != nil {
		return err
	}
	if !includeSecureSignature || commit.SecureSignature == nil {
		hashUint32(state, 0)
		return nil
	}
	hashUint32(state, 1)
	hashBytes(state, commit.SecureSignature.Data)
	hashBytes(state, commit.SecureSignature.Signature)
	return nil
}

func hashObjectMerge(state hash.Hash, merge *garamiv1.ObjectIdMerge) error {
	if merge == nil {
		return fmt.Errorf("missing merge")
	}
	if len(merge.Adds) != len(merge.Removes)+1 {
		return fmt.Errorf(
			"merge must have one more add than remove, got %d adds and %d removes",
			len(merge.Adds),
			len(merge.Removes),
		)
	}

	hashLength(state, len(merge.Adds)+len(merge.Removes))
	for index, add := range merge.Adds {
		if err := hashObjectID(state, add, garamiv1.ObjectKind_OBJECT_KIND_TREE); err != nil {
			return err
		}
		if index < len(merge.Removes) {
			if err := hashObjectID(
				state,
				merge.Removes[index],
				garamiv1.ObjectKind_OBJECT_KIND_TREE,
			); err != nil {
				return err
			}
		}
	}
	return nil
}

func hashStringMerge(state hash.Hash, merge *garamiv1.StringMerge) error {
	if merge == nil {
		return fmt.Errorf("missing merge")
	}
	if len(merge.Adds) != len(merge.Removes)+1 {
		return fmt.Errorf(
			"merge must have one more add than remove, got %d adds and %d removes",
			len(merge.Adds),
			len(merge.Removes),
		)
	}

	hashLength(state, len(merge.Adds)+len(merge.Removes))
	for index, add := range merge.Adds {
		hashBytes(state, []byte(add))
		if index < len(merge.Removes) {
			hashBytes(state, []byte(merge.Removes[index]))
		}
	}
	return nil
}

func hashSignature(state hash.Hash, signature *garamiv1.Signature, name string) error {
	if signature == nil {
		return fmt.Errorf("missing %s signature", name)
	}
	if signature.Timestamp == nil {
		return fmt.Errorf("missing %s timestamp", name)
	}
	hashBytes(state, []byte(signature.Name))
	hashBytes(state, []byte(signature.Email))
	hashInt64(state, signature.Timestamp.MillisSinceEpoch)
	hashInt32(state, signature.Timestamp.TzOffsetMinutes)
	return nil
}

func hashCopy(state hash.Hash, copyHistory *garamiv1.CopyHistory) error {
	if err := validateRepoPath(copyHistory.CurrentPath); err != nil {
		return err
	}
	hashBytes(state, []byte(copyHistory.CurrentPath))
	if err := hashDigestSequence(state, copyHistory.Parents, "copy parent"); err != nil {
		return err
	}
	hashBytes(state, copyHistory.Salt)
	return nil
}

func hashDigestSequence(state hash.Hash, digests [][]byte, name string) error {
	hashLength(state, len(digests))
	for _, digest := range digests {
		if len(digest) != blake2b.Size {
			return fmt.Errorf("%s ID must be %d bytes, got %d", name, blake2b.Size, len(digest))
		}
		hashBytes(state, digest)
	}
	return nil
}

func hashObjectID(
	state hash.Hash,
	id *garamiv1.ObjectId,
	expected garamiv1.ObjectKind,
) error {
	if id == nil {
		return fmt.Errorf("missing %s object ID", expected)
	}
	if id.Kind != expected {
		return fmt.Errorf("object ID kind = %s, want %s", id.Kind, expected)
	}
	if len(id.Digest) != blake2b.Size {
		return fmt.Errorf("object ID must be %d bytes, got %d", blake2b.Size, len(id.Digest))
	}
	hashBytes(state, id.Digest)
	return nil
}

func hashLength(state hash.Hash, length int) {
	hashUint64(state, uint64(length))
}

func hashBytes(state hash.Hash, value []byte) {
	hashLength(state, len(value))
	_, _ = state.Write(value)
}

func hashBool(state hash.Hash, value bool) {
	if value {
		_, _ = state.Write([]byte{1})
		return
	}
	_, _ = state.Write([]byte{0})
}

func hashUint32(state hash.Hash, value uint32) {
	var encoded [4]byte
	binary.LittleEndian.PutUint32(encoded[:], value)
	_, _ = state.Write(encoded[:])
}

func hashInt32(state hash.Hash, value int32) {
	hashUint32(state, uint32(value))
}

func hashUint64(state hash.Hash, value uint64) {
	var encoded [8]byte
	binary.LittleEndian.PutUint64(encoded[:], value)
	_, _ = state.Write(encoded[:])
}

func hashInt64(state hash.Hash, value int64) {
	hashUint64(state, uint64(value))
}
