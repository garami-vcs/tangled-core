package browser

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bluesky-social/indigo/atproto/identity"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"tangled.org/core/garami/client"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
	"tangled.org/core/xrpc/serviceauth"
)

const extraCALimit = 1024 * 1024

// ServiceConfig controls discovery, TLS, and per-view resource limits.
type ServiceConfig struct {
	EndpointOverride string
	CacheRoot        string
	ExtraCAPath      string
	MaximumBytes     int64
	Timeout          time.Duration
	HistoryLimit     int
	AllowInsecure    bool
}

// IdentityResolver resolves the Knot DID document used for #tangled_ashi discovery.
type IdentityResolver interface {
	ResolveIdent(context.Context, string) (*identity.Identity, error)
}

// Service performs one complete state-pinned browser read.
type Service struct {
	resolver IdentityResolver
	config   ServiceConfig
}

// Snapshot is safe to render only after FetchComplete validates its state and selected ref.
type Snapshot struct {
	Advertisement *client.Advertisement
	Selected      client.SelectedRef
	View          *View
	History       []CommitSummary
}

// NewService creates a native browser service. CacheRoot is mandatory because regular-file
// downloads must remain valid after the selective stream and its staging directory are closed.
func NewService(resolver IdentityResolver, config ServiceConfig) (*Service, error) {
	if resolver == nil && config.EndpointOverride == "" {
		return nil, fmt.Errorf("native browser requires a DID resolver")
	}
	if config.CacheRoot == "" || !filepath.IsAbs(config.CacheRoot) {
		return nil, fmt.Errorf("native browser cache root must be an absolute path")
	}
	if config.HistoryLimit <= 0 {
		config.HistoryLimit = DefaultHistoryLimit
	}
	if config.HistoryLimit > MaximumHistoryLimit {
		return nil, fmt.Errorf(
			"native browser history limit cannot exceed %d",
			MaximumHistoryLimit,
		)
	}
	if config.ExtraCAPath != "" && !filepath.IsAbs(config.ExtraCAPath) {
		return nil, fmt.Errorf("native browser extra CA path must be absolute")
	}
	return &Service{resolver: resolver, config: config}, nil
}

// Read negotiates and resolves one bookmark/path view. A stale pinned state is renegotiated once.
func (service *Service) Read(
	ctx context.Context,
	repositoryID string,
	knot string,
	bookmark string,
	repositoryPath string,
) (*Snapshot, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		snapshot, err := service.readOnce(ctx, repositoryID, knot, bookmark, repositoryPath)
		if err == nil {
			return snapshot, nil
		}
		lastErr = err
		if !errors.Is(err, client.ErrStale) {
			break
		}
	}
	return nil, lastErr
}

func (service *Service) readOnce(
	ctx context.Context,
	repositoryID string,
	knot string,
	bookmark string,
	repositoryPath string,
) (*Snapshot, error) {
	serviceDID, endpoint, err := service.discover(ctx, knot)
	if err != nil {
		return nil, err
	}
	connection, err := dialRepository(endpoint, service.config)
	if err != nil {
		return nil, err
	}
	defer connection.Close()

	transport, err := client.New(
		garamiv1.NewRepositoryClient(connection),
		client.Config{
			CacheRoot:    service.config.CacheRoot,
			MaximumBytes: service.config.MaximumBytes,
			Timeout:      service.config.Timeout,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("configure native browser transport: %w", err)
	}
	advertisement, err := transport.Negotiate(ctx, repositoryID)
	if err != nil {
		return nil, err
	}
	if advertisement.ServiceDID != serviceDID {
		return nil, fmt.Errorf(
			"Ashi service DID = %q, want plain Knot DID %q",
			advertisement.ServiceDID,
			serviceDID,
		)
	}
	selected, err := advertisement.SelectBookmark(bookmark)
	if err != nil {
		return nil, err
	}
	snapshot := &Snapshot{Advertisement: advertisement, Selected: selected}
	if selected.Absent || selected.Conflict {
		snapshot.View, err = New(nil).Browse(selected, repositoryPath)
		return snapshot, err
	}

	session, err := transport.Start(ctx, advertisement, selected)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	reader := New(session)
	snapshot.View, err = reader.Browse(selected, repositoryPath)
	if err != nil {
		return nil, err
	}
	snapshot.History, err = reader.History(selected, service.config.HistoryLimit)
	if err != nil {
		return nil, err
	}
	if err := session.Complete(); err != nil {
		return nil, err
	}
	return snapshot, nil
}

func (service *Service) discover(ctx context.Context, knot string) (string, string, error) {
	knotHost, err := normalizeKnotHost(knot)
	if err != nil {
		return "", "", err
	}
	knotDID := serviceauth.DidWeb(knotHost).String()
	if service.config.EndpointOverride != "" {
		return knotDID, service.config.EndpointOverride, nil
	}
	ident, err := service.resolver.ResolveIdent(ctx, knotDID)
	if err != nil {
		return "", "", fmt.Errorf("resolve Knot DID %s: %w", knotDID, err)
	}
	if ident.DID.String() != knotDID {
		return "", "", fmt.Errorf("Knot DID resolution returned %s, want %s", ident.DID, knotDID)
	}
	endpoint := ident.GetServiceEndpoint("tangled_ashi")
	if endpoint == "" {
		return "", "", fmt.Errorf("Knot DID %s does not advertise #tangled_ashi", knotDID)
	}
	return knotDID, endpoint, nil
}

func normalizeKnotHost(value string) (string, error) {
	raw := value
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "", fmt.Errorf("invalid Knot endpoint %q", value)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Path != "" && parsed.Path != "/") {
		return "", fmt.Errorf("Knot endpoint must contain only a URL authority")
	}
	return parsed.Host, nil
}

func dialRepository(endpoint string, config ServiceConfig) (*grpc.ClientConn, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("invalid Ashi service endpoint %q", endpoint)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Path != "" && parsed.Path != "/") {
		return nil, fmt.Errorf("Ashi gRPC endpoint must contain only a URL authority")
	}

	var transport credentials.TransportCredentials
	switch parsed.Scheme {
	case "https":
		roots, err := nativeRootPool(config.ExtraCAPath)
		if err != nil {
			return nil, err
		}
		transport = credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    roots,
			ServerName: parsed.Hostname(),
		})
	case "http":
		if !config.AllowInsecure {
			return nil, fmt.Errorf("insecure Ashi endpoint is disabled")
		}
		transport = insecure.NewCredentials()
	default:
		return nil, fmt.Errorf("Ashi endpoint must use https")
	}
	connection, err := grpc.NewClient(
		"dns:///"+parsed.Host,
		grpc.WithTransportCredentials(transport),
	)
	if err != nil {
		return nil, fmt.Errorf("create Ashi gRPC client: %w", err)
	}
	return connection, nil
}

func nativeRootPool(extraCAPath string) (*x509.CertPool, error) {
	roots, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("load native TLS roots: %w", err)
	}
	if extraCAPath == "" {
		return roots, nil
	}
	file, err := os.Open(extraCAPath)
	if err != nil {
		return nil, fmt.Errorf("open native browser extra CA: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspect native browser extra CA: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > extraCALimit {
		return nil, fmt.Errorf("native browser extra CA must be a regular file no larger than 1 MiB")
	}
	encoded, err := io.ReadAll(io.LimitReader(file, extraCALimit+1))
	if err != nil {
		return nil, fmt.Errorf("read native browser extra CA: %w", err)
	}
	if len(encoded) > extraCALimit {
		return nil, fmt.Errorf("native browser extra CA exceeds 1 MiB")
	}
	if !roots.AppendCertsFromPEM(encoded) {
		return nil, fmt.Errorf("native browser extra CA contains no certificates")
	}
	return roots, nil
}
