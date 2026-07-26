package browser

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bluesky-social/indigo/atproto/identity"
	"github.com/bluesky-social/indigo/atproto/syntax"
)

func TestServiceDiscoversAshiByFragmentAndUsesPlainKnotDID(t *testing.T) {
	resolver := &fakeIdentityResolver{}
	service, err := NewService(resolver, ServiceConfig{CacheRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	serviceDID, endpoint, err := service.discover(t.Context(), "knot.example")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if serviceDID != "did:web:knot.example" {
		t.Fatalf("service DID = %q, want plain Knot DID", serviceDID)
	}
	if endpoint != "https://ashi.knot.example" {
		t.Fatalf("endpoint = %q", endpoint)
	}
	if resolver.requested != "did:web:knot.example" {
		t.Fatalf("resolved DID = %q", resolver.requested)
	}
}

func TestServiceEndpointOverrideStillDerivesPlainKnotDID(t *testing.T) {
	service, err := NewService(nil, ServiceConfig{
		CacheRoot:        t.TempDir(),
		EndpointOverride: "https://127.0.0.1:5443",
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	serviceDID, endpoint, err := service.discover(t.Context(), "localhost:5555")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if serviceDID != "did:web:localhost%3A5555" {
		t.Fatalf("service DID = %q, want encoded plain Knot DID", serviceDID)
	}
	if endpoint != "https://127.0.0.1:5443" {
		t.Fatalf("endpoint = %q", endpoint)
	}
}

func TestServiceRejectsRelativeCacheAndExtraCAPaths(t *testing.T) {
	if _, err := NewService(&fakeIdentityResolver{}, ServiceConfig{
		CacheRoot: "relative",
	}); err == nil {
		t.Fatal("NewService accepted a relative cache root")
	}
	if _, err := NewService(&fakeIdentityResolver{}, ServiceConfig{
		CacheRoot:   t.TempDir(),
		ExtraCAPath: "relative",
	}); err == nil {
		t.Fatal("NewService accepted a relative extra CA path")
	}
}

func TestNativeRootPoolRejectsOversizedExtraCA(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ca.pem")
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create extra CA: %v", err)
	}
	if err := file.Truncate(extraCALimit + 1); err != nil {
		t.Fatalf("size extra CA: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close extra CA: %v", err)
	}
	if _, err := nativeRootPool(path); err == nil {
		t.Fatal("nativeRootPool accepted an oversized extra CA")
	}
}

type fakeIdentityResolver struct {
	requested string
}

func (resolver *fakeIdentityResolver) ResolveIdent(
	_ context.Context,
	requested string,
) (*identity.Identity, error) {
	resolver.requested = requested
	did, err := syntax.ParseDID(requested)
	if err != nil {
		return nil, err
	}
	return &identity.Identity{
		DID: did,
		Services: map[string]identity.ServiceEndpoint{
			"tangled_ashi": {
				Type: "GaramiRepository",
				URL:  "https://ashi.knot.example",
			},
		},
	}, nil
}
