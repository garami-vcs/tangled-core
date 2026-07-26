package object

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
)

const semanticFixtureSHA256 = "1477f5ebfc0129e9830c3b19f9761ae59ede27b38d48bf98a30456378f9b4910"

func TestSemanticHashV1CanonicalCorpus(t *testing.T) {
	encoded, err := os.ReadFile("testdata/semantic-hash-v1.json")
	if err != nil {
		t.Fatalf("read canonical corpus: %v", err)
	}
	actualChecksum := fmt.Sprintf("%x", sha256.Sum256(encoded))
	if actualChecksum != semanticFixtureSHA256 {
		t.Fatalf("canonical corpus SHA-256 = %s, want %s", actualChecksum, semanticFixtureSHA256)
	}

	var corpus semanticCorpus
	if err := json.Unmarshal(encoded, &corpus); err != nil {
		t.Fatalf("decode canonical corpus: %v", err)
	}
	for _, vector := range corpus.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			verifySemanticVector(t, vector, "")
		})
	}
	for _, vector := range corpus.InvalidVectors {
		t.Run(vector.Name, func(t *testing.T) {
			verifySemanticVector(t, vector.semanticVector, vector.Error)
		})
	}
}

type semanticCorpus struct {
	Vectors        []semanticVector        `json:"vectors"`
	InvalidVectors []invalidSemanticVector `json:"invalid_vectors"`
}

type semanticVector struct {
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	BodyHex         string `json:"body_hex"`
	SemanticIDHex   string `json:"semantic_id_hex"`
	SigningBytesHex string `json:"signing_bytes_hex"`
}

type invalidSemanticVector struct {
	semanticVector
	Error string `json:"error"`
}

func (vector *invalidSemanticVector) UnmarshalJSON(encoded []byte) error {
	type wire invalidSemanticVector
	var value struct {
		wire
		Name    string `json:"name"`
		Kind    string `json:"kind"`
		BodyHex string `json:"body_hex"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(encoded, &value); err != nil {
		return err
	}
	vector.semanticVector = semanticVector{
		Name:    value.Name,
		Kind:    value.Kind,
		BodyHex: value.BodyHex,
	}
	vector.Error = value.Error
	return nil
}

func verifySemanticVector(t *testing.T, vector semanticVector, expectedError string) {
	t.Helper()
	body, err := hex.DecodeString(vector.BodyHex)
	if err != nil {
		t.Fatalf("decode body: %v", err)
	}
	path := filepath.Join(t.TempDir(), "object")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write body: %v", err)
	}
	expected := ID{Kind: fixtureKind(t, vector.Kind)}
	if vector.SemanticIDHex != "" {
		expected.Digest = mustDigest(t, vector.SemanticIDHex)
	}
	_, err = VerifyPath(path, expected)
	if expectedError == "" {
		if err != nil {
			t.Fatalf("VerifyPath: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), expectedError) {
		t.Fatalf("VerifyPath error = %v, want containing %q", err, expectedError)
	}
}

func fixtureKind(t *testing.T, name string) garamiv1.ObjectKind {
	t.Helper()
	switch name {
	case "file":
		return garamiv1.ObjectKind_OBJECT_KIND_FILE
	case "symlink":
		return garamiv1.ObjectKind_OBJECT_KIND_SYMLINK
	case "tree":
		return garamiv1.ObjectKind_OBJECT_KIND_TREE
	case "commit":
		return garamiv1.ObjectKind_OBJECT_KIND_COMMIT
	case "copy":
		return garamiv1.ObjectKind_OBJECT_KIND_COPY
	default:
		t.Fatalf("unknown fixture object kind %q", name)
		return garamiv1.ObjectKind_OBJECT_KIND_UNSPECIFIED
	}
}

func TestObjectIDsMatchGaramiV1GoldenFixtures(t *testing.T) {
	treeDigest := mustDigest(
		t,
		"482ae5a29fbe856c7272f2071b8b0f0359ee2d89ff392b8a900643fbd0836ecc"+
			"d067b8bf41909e206c90d45d6e7d8b6686b93ecaee5fe1a9060d87b672101310",
	)
	zeroSignature := &garamiv1.Signature{
		Timestamp: &garamiv1.Timestamp{},
	}

	cases := []struct {
		name     string
		kind     garamiv1.ObjectKind
		body     []byte
		expected string
	}{
		{
			name: "file",
			kind: garamiv1.ObjectKind_OBJECT_KIND_FILE,
			body: []byte("abc"),
			expected: "ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d1" +
				"7d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923",
		},
		{
			name: "symlink",
			kind: garamiv1.ObjectKind_OBJECT_KIND_SYMLINK,
			body: []byte("abc"),
			expected: "ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d1" +
				"7d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923",
		},
		{
			name:     "empty tree",
			kind:     garamiv1.ObjectKind_OBJECT_KIND_TREE,
			body:     metadata(t, &garamiv1.Tree{}),
			expected: hex.EncodeToString(treeDigest[:]),
		},
		{
			name: "copy history",
			kind: garamiv1.ObjectKind_OBJECT_KIND_COPY,
			body: metadata(t, &garamiv1.CopyHistory{CurrentPath: "a"}),
			expected: "b0c1c42acbac23adfc726f288200180fd1c655fad7874c912a64c494dcdfb1d7d" +
				"f7bc07353c567a2f4e0a932d8e6d1f08419325ecb40ded04ef45dd19dbc2592",
		},
		{
			name: "commit",
			kind: garamiv1.ObjectKind_OBJECT_KIND_COMMIT,
			body: metadata(t, &garamiv1.Commit{
				RootTree: &garamiv1.ObjectIdMerge{
					Adds: []*garamiv1.ObjectId{{
						Kind:   garamiv1.ObjectKind_OBJECT_KIND_TREE,
						Digest: treeDigest[:],
					}},
				},
				ChangeId:       repeatedByte(4, 16),
				Author:         zeroSignature,
				Committer:      zeroSignature,
				ConflictLabels: &garamiv1.StringMerge{Adds: []string{""}},
			}),
			expected: "ba67a9d88a2ffdc553bf76cc90154434408132c6df960a25df57173e102e0a1b3" +
				"b69398510f9579de42ce79d6a5cd9a8ecf60b306633a318cafa40900dd249ab",
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "object")
			if err := os.WriteFile(path, test.body, 0o600); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			expected := ID{Kind: test.kind, Digest: mustDigest(t, test.expected)}
			verified, err := VerifyPath(path, expected)
			if err != nil {
				t.Fatalf("VerifyPath: %v", err)
			}
			if verified.ID != expected {
				t.Fatalf("verified ID = %v, want %v", verified.ID, expected)
			}
		})
	}
}

func TestVerifyPathRejectsUnsortedTree(t *testing.T) {
	fileID := &garamiv1.ObjectId{
		Kind:   garamiv1.ObjectKind_OBJECT_KIND_FILE,
		Digest: make([]byte, IDLength),
	}
	tree := &garamiv1.Tree{Entries: []*garamiv1.TreeEntry{
		{
			Name: "z",
			Value: &garamiv1.TreeValue{
				Value: &garamiv1.TreeValue_File{
					File: &garamiv1.FileValue{Id: fileID},
				},
			},
		},
		{
			Name: "a",
			Value: &garamiv1.TreeValue{
				Value: &garamiv1.TreeValue_File{
					File: &garamiv1.FileValue{Id: fileID},
				},
			},
		},
	}}
	path := filepath.Join(t.TempDir(), "tree")
	if err := os.WriteFile(path, metadata(t, tree), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	_, err := VerifyPath(path, ID{
		Kind: garamiv1.ObjectKind_OBJECT_KIND_TREE,
	})
	if err == nil {
		t.Fatal("VerifyPath accepted an unsorted tree")
	}
}

func metadata(t *testing.T, message proto.Message) []byte {
	t.Helper()
	payload, err := proto.Marshal(message)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	return append(append([]byte(nil), metadataPrefix...), payload...)
}

func mustDigest(t *testing.T, encoded string) [IDLength]byte {
	t.Helper()
	value, err := hex.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decode digest: %v", err)
	}
	if len(value) != IDLength {
		t.Fatalf("digest length = %d, want %d", len(value), IDLength)
	}
	var digest [IDLength]byte
	copy(digest[:], value)
	return digest
}

func repeatedByte(value byte, count int) []byte {
	result := make([]byte, count)
	for index := range result {
		result[index] = value
	}
	return result
}
