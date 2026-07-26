package state

import (
	"testing"

	ec "tangled.org/core/eventconsumer"
)

func TestStreamSourcePreservesLocalTransport(t *testing.T) {
	for _, kind := range []ec.Kind{ec.KindKnot, ec.KindSpindle} {
		t.Run(string(kind), func(t *testing.T) {
			source := streamSource(kind, "http://localhost:5555")
			if source.Kind != kind {
				t.Fatalf("Kind = %q, want %q", source.Kind, kind)
			}
			if source.Host != "localhost:5555" {
				t.Fatalf("Host = %q, want localhost:5555", source.Host)
			}
			if !source.NoTLS {
				t.Fatal("localhost source should use the non-TLS development transport")
			}
		})
	}
}

func TestStreamSourceDefaultsPublicHostsToTLS(t *testing.T) {
	for _, kind := range []ec.Kind{ec.KindKnot, ec.KindSpindle} {
		t.Run(string(kind), func(t *testing.T) {
			source := streamSource(kind, "https://code.example")
			if source.Kind != kind {
				t.Fatalf("Kind = %q, want %q", source.Kind, kind)
			}
			if source.Host != "code.example" {
				t.Fatalf("Host = %q, want code.example", source.Host)
			}
			if source.NoTLS {
				t.Fatal("public source should use TLS")
			}
		})
	}
}
