package garamiprotos

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

func TestPinnedProtocolArtifacts(t *testing.T) {
	expected := map[string]string{
		"garami/v1/repository.descriptor.pb":  "b02669125008924757c7176895ac63a9b0b5a30d7702ed7888a1bb6b770fec05",
		"garami/v1/repository.proto":          "f712f66af2560ecb55a341c74d091c3fdbaa9d4d9016ded7c5b97515043b4865",
		"gen/garami/v1/repository.pb.go":      "d625afea10ef7010dde8b1e0b3ffc6c918f4e2a55da555ca0490e17340e8c99f",
		"gen/garami/v1/repository_grpc.pb.go": "a06e2c9eab51b85ff2862f9c5c4aa1319dcc103b85cffc2da12207d4ae4f9257",
	}

	for path, want := range expected {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read pinned artifact: %v", err)
			}
			digest := sha256.Sum256(data)
			if got := hex.EncodeToString(digest[:]); got != want {
				t.Fatalf("SHA-256 = %s, want %s; sync and regenerate from canonical Garami", got, want)
			}
		})
	}
}
