// Package client implements Tangled's bounded Garami browser-read transport.
package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"
	"unicode"

	"github.com/bluesky-social/indigo/atproto/syntax"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"tangled.org/core/garami/object"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
	"tangled.org/core/repoident"
)

const (
	SelectiveFetchCapability = "selective-reachability-fetch"

	grpcMessageLimit         = 4 * 1024 * 1024
	objectChunkLimit         = 1024 * 1024
	maxRefCount              = 4096
	maxRefTerms              = 4096
	maxObjectRequests        = 4096
	protocolMajor     uint32 = 1
	protocolMinor     uint32 = 1
	objectMajor       uint32 = 1
	objectMinor       uint32 = 0
)

// ErrStale reports that Ashi rejected the pinned repository state.
var ErrStale = errors.New("Garami repository state changed")

// Config bounds one browser fetch independently of Ashi's advertised limits.
type Config struct {
	TemporaryRoot string
	CacheRoot     string
	MaximumBytes  int64
	Timeout       time.Duration
}

// Client negotiates and opens selective, published-ref-scoped fetches.
type Client struct {
	rpc    repositoryRPC
	config Config
	cache  *DiskCache
}

// New creates a browser-read client around a generated Garami client.
func New(rpc garamiv1.RepositoryClient, config Config) (*Client, error) {
	cache, err := configuredCache(config)
	if err != nil {
		return nil, err
	}
	return &Client{
		rpc:    generatedRPC{client: rpc},
		config: withConfigDefaults(config),
		cache:  cache,
	}, nil
}

func newWithRPC(rpc repositoryRPC, config Config) (*Client, error) {
	cache, err := configuredCache(config)
	if err != nil {
		return nil, err
	}
	return &Client{rpc: rpc, config: withConfigDefaults(config), cache: cache}, nil
}

func configuredCache(config Config) (*DiskCache, error) {
	if config.CacheRoot == "" {
		return nil, nil
	}
	return NewDiskCache(config.CacheRoot)
}

func withConfigDefaults(config Config) Config {
	if config.MaximumBytes <= 0 {
		config.MaximumBytes = 256 * 1024 * 1024
	}
	if config.Timeout <= 0 {
		config.Timeout = 20 * time.Second
	}
	return config
}

// Advertisement is a validated, pinned view of the current published refs.
type Advertisement struct {
	RepositoryID       string
	ServiceDID         string
	DefaultBookmark    string
	StateID            [object.IDLength]byte
	MaximumObjectBytes uint64
	MaximumFetchBytes  uint64
	Refs               []*garamiv1.Ref
}

// Negotiate requires Garami protocol 1.1 selective fetch and object format 1.0.
func (client *Client) Negotiate(ctx context.Context, repositoryID string) (*Advertisement, error) {
	if _, err := repoident.NewRepoDid(repositoryID); err != nil {
		return nil, fmt.Errorf("invalid repository DID: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, client.config.Timeout)
	defer cancel()

	response, err := client.rpc.Negotiate(
		ctx,
		&garamiv1.NegotiateRequest{
			RepositoryId: repositoryID,
			ProtocolVersions: []*garamiv1.ProtocolVersion{{
				Major: protocolMajor,
				Minor: protocolMinor,
			}},
			ObjectVersions: []*garamiv1.ProtocolVersion{{
				Major: objectMajor,
				Minor: objectMinor,
			}},
			Capabilities: []string{SelectiveFetchCapability},
		},
	)
	if err != nil {
		return nil, classifyRPCError("negotiate", err)
	}
	return validateAdvertisement(repositoryID, response)
}

// SelectedRef is one explicitly advertised published bookmark and all commit terms in its target.
type SelectedRef struct {
	Ref       *garamiv1.Ref
	CommitIDs []object.ID
	Conflict  bool
	Absent    bool
}

// SelectBookmark validates and selects an advertised bookmark. An empty name selects the default.
func (advertisement *Advertisement) SelectBookmark(name string) (SelectedRef, error) {
	if name == "" {
		name = advertisement.DefaultBookmark
	}
	for _, reference := range advertisement.Refs {
		if reference.Kind != garamiv1.RefKind_REF_KIND_BOOKMARK || reference.Name != name {
			continue
		}
		commits, absent, err := targetCommits(reference.Target)
		if err != nil {
			return SelectedRef{}, fmt.Errorf("bookmark %q: %w", name, err)
		}
		return SelectedRef{
			Ref:       proto.Clone(reference).(*garamiv1.Ref),
			CommitIDs: commits,
			Conflict:  len(reference.Target.Terms) > 1,
			Absent:    absent,
		}, nil
	}
	return SelectedRef{}, fmt.Errorf("published bookmark %q was not advertised", name)
}

// Start opens a selective fetch pinned to exactly one advertised bookmark.
func (client *Client) Start(
	ctx context.Context,
	advertisement *Advertisement,
	selected SelectedRef,
) (*Session, error) {
	if advertisement == nil || selected.Ref == nil {
		return nil, fmt.Errorf("advertisement and selected bookmark are required")
	}
	if selected.Ref.Kind != garamiv1.RefKind_REF_KIND_BOOKMARK {
		return nil, fmt.Errorf("browser fetch requires a bookmark selector")
	}
	if !advertisesRef(advertisement.Refs, selected.Ref) {
		return nil, fmt.Errorf("selected bookmark does not match the pinned advertisement")
	}

	sessionContext, cancel := context.WithTimeout(ctx, client.config.Timeout)
	stream, err := client.rpc.Fetch(sessionContext)
	if err != nil {
		cancel()
		return nil, classifyRPCError("start fetch", err)
	}
	temporaryRoot := client.config.TemporaryRoot
	if client.cache != nil {
		temporaryRoot, err = client.cache.stagingRoot()
		if err != nil {
			cancel()
			return nil, err
		}
	}
	tempDir, err := os.MkdirTemp(temporaryRoot, "garami-web-fetch-*")
	if err != nil {
		cancel()
		return nil, fmt.Errorf("create fetch temporary directory: %w", err)
	}
	session := &Session{
		stream:        stream,
		cancel:        cancel,
		tempDir:       tempDir,
		advertisement: advertisement,
		selected:      selected,
		maximumBytes:  uint64(client.config.MaximumBytes),
		requested:     make(map[string]struct{}),
		cache:         client.cache,
	}
	session.maximumBytes = min(session.maximumBytes, advertisement.MaximumFetchBytes)
	if err := stream.Send(&garamiv1.FetchRequest{
		Message: &garamiv1.FetchRequest_Start{
			Start: &garamiv1.FetchStart{
				RepositoryId:    advertisement.RepositoryID,
				ExpectedStateId: advertisement.StateID[:],
				Refs: []*garamiv1.Ref{{
					Kind: selected.Ref.Kind,
					Name: selected.Ref.Name,
				}},
			},
		},
	}); err != nil {
		session.Close()
		return nil, classifyRPCError("send fetch start", err)
	}
	return session, nil
}

// Session is one state-pinned selective fetch. It is not safe for concurrent use.
type Session struct {
	stream        fetchStream
	cancel        context.CancelFunc
	tempDir       string
	advertisement *Advertisement
	selected      SelectedRef
	maximumBytes  uint64
	receivedBytes uint64
	requested     map[string]struct{}
	verified      []*object.Verified
	staged        []*object.Verified
	cache         *DiskCache
	activated     bool
	complete      bool
}

// FetchObject requests one typed object inside Ashi's captured reachable plan.
func (session *Session) FetchObject(id object.ID) (*object.Verified, error) {
	if session.complete {
		return nil, fmt.Errorf("fetch session is already complete")
	}
	if len(session.requested) >= maxObjectRequests {
		return nil, fmt.Errorf("selective fetch exceeds %d object requests", maxObjectRequests)
	}
	key := id.Key()
	if _, duplicate := session.requested[key]; duplicate {
		return nil, fmt.Errorf("object %s was requested more than once", key)
	}
	session.requested[key] = struct{}{}
	// Ashi distinguishes selective clients from eager clone clients by the first continuation
	// after FetchStart. Always send at least the first object request, even if it is cached.
	if session.activated && session.cache != nil {
		if verified, ok := session.cache.lookup(
			session.advertisement.RepositoryID,
			session.advertisement.StateID,
			id,
		); ok {
			session.verified = append(session.verified, verified)
			return verified, nil
		}
	}

	if err := session.stream.Send(&garamiv1.FetchRequest{
		Message: &garamiv1.FetchRequest_MissingObject{
			MissingObject: id.Wire(),
		},
	}); err != nil {
		return nil, classifyRPCError("request fetch object", err)
	}
	session.activated = true

	file, err := os.CreateTemp(session.tempDir, "object-*")
	if err != nil {
		return nil, fmt.Errorf("create temporary object: %w", err)
	}
	path := file.Name()
	keep := false
	defer func() {
		_ = file.Close()
		if !keep {
			_ = os.Remove(path)
		}
	}()

	var offset uint64
	for {
		response, err := session.stream.Recv()
		if err != nil {
			return nil, classifyRPCError("receive fetch object", err)
		}
		if proto.Size(response) > grpcMessageLimit {
			return nil, fmt.Errorf("fetch response exceeds %d-byte gRPC envelope limit", grpcMessageLimit)
		}
		chunk := response.GetObject()
		if chunk == nil {
			return nil, fmt.Errorf("fetch completed before requested object was received")
		}
		actualID, err := object.ParseID(chunk.ObjectId)
		if err != nil {
			return nil, fmt.Errorf("invalid object chunk ID: %w", err)
		}
		if actualID != id {
			return nil, fmt.Errorf("received interleaved or unrequested object %s", actualID.Key())
		}
		if chunk.Offset != offset {
			return nil, fmt.Errorf("object chunk offset = %d, want %d", chunk.Offset, offset)
		}
		if len(chunk.Data) > objectChunkLimit {
			return nil, fmt.Errorf("object chunk exceeds %d-byte limit", objectChunkLimit)
		}
		if len(chunk.Data) == 0 && !chunk.End {
			return nil, fmt.Errorf("empty non-final object chunk")
		}

		nextOffset, ok := addWithin(offset, uint64(len(chunk.Data)), session.advertisement.MaximumObjectBytes)
		if !ok {
			return nil, fmt.Errorf("object exceeds Ashi's advertised object limit")
		}
		nextTotal, ok := addWithin(
			session.receivedBytes,
			uint64(len(chunk.Data)),
			session.maximumBytes,
		)
		if !ok {
			return nil, fmt.Errorf("native repository is too large to browse within the configured limit")
		}
		if _, err := file.Write(chunk.Data); err != nil {
			return nil, fmt.Errorf("write temporary object: %w", err)
		}
		offset = nextOffset
		session.receivedBytes = nextTotal
		if chunk.End {
			break
		}
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close temporary object: %w", err)
	}
	verified, err := object.VerifyPath(path, id)
	if err != nil {
		return nil, fmt.Errorf("verify fetched object: %w", err)
	}
	keep = true
	session.verified = append(session.verified, verified)
	session.staged = append(session.staged, verified)
	return verified, nil
}

// Complete half-closes the request stream and validates the pinned state and selected ref.
func (session *Session) Complete() error {
	if session.complete {
		return nil
	}
	if !session.activated {
		return fmt.Errorf("selective fetch requires at least one object request")
	}
	if err := session.stream.CloseSend(); err != nil {
		return classifyRPCError("finish fetch requests", err)
	}
	response, err := session.stream.Recv()
	if err != nil {
		return classifyRPCError("receive fetch completion", err)
	}
	if proto.Size(response) > grpcMessageLimit {
		return fmt.Errorf("fetch completion exceeds %d-byte gRPC envelope limit", grpcMessageLimit)
	}
	complete := response.GetComplete()
	if complete == nil {
		return fmt.Errorf("received an object after closing selective fetch requests")
	}
	if !bytes.Equal(complete.StateId, session.advertisement.StateID[:]) {
		return fmt.Errorf("fetch completed at a different repository state")
	}
	if len(complete.Refs) != 1 || !proto.Equal(complete.Refs[0], session.selected.Ref) {
		return fmt.Errorf("fetch completion did not preserve the selected published bookmark")
	}
	if _, err := session.stream.Recv(); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("fetch stream continued after completion")
		}
		return classifyRPCError("close fetch response", err)
	}
	if session.cache != nil {
		if err := session.cache.publish(
			session.advertisement.RepositoryID,
			session.advertisement.StateID,
			session.staged,
		); err != nil {
			return err
		}
	}
	session.complete = true
	return nil
}

// Verified returns all objects verified or loaded from the state-scoped cache during this session.
func (session *Session) Verified() []*object.Verified {
	return slices.Clone(session.verified)
}

// Close cancels the stream and removes all temporary objects.
func (session *Session) Close() {
	if session.cancel != nil {
		session.cancel()
		session.cancel = nil
	}
	if session.tempDir != "" {
		_ = os.RemoveAll(session.tempDir)
		session.tempDir = ""
	}
}

func validateAdvertisement(
	requestedRepository string,
	response *garamiv1.NegotiateResponse,
) (*Advertisement, error) {
	if response == nil {
		return nil, fmt.Errorf("Ashi returned an empty negotiation")
	}
	if response.RepositoryId != requestedRepository {
		return nil, fmt.Errorf(
			"negotiated repository ID = %q, want %q",
			response.RepositoryId,
			requestedRepository,
		)
	}
	if _, err := syntax.ParseDID(response.ServiceDid); err != nil {
		return nil, fmt.Errorf("Ashi returned an invalid service DID: %w", err)
	}
	if response.ProtocolVersion == nil ||
		response.ProtocolVersion.Major != protocolMajor ||
		response.ProtocolVersion.Minor < protocolMinor {
		return nil, fmt.Errorf("Ashi did not negotiate Garami protocol 1.1 or newer")
	}
	if response.ObjectVersion == nil ||
		response.ObjectVersion.Major != objectMajor {
		return nil, fmt.Errorf("Ashi did not negotiate Garami object format 1.x")
	}
	if !slices.Contains(response.Capabilities, SelectiveFetchCapability) {
		return nil, fmt.Errorf("Ashi does not advertise %q", SelectiveFetchCapability)
	}
	if response.MaximumObjectBytes == 0 ||
		response.MaximumRequestBytes == 0 ||
		response.MaximumConcurrentStreams == 0 {
		return nil, fmt.Errorf("Ashi advertised an invalid zero resource limit")
	}
	if len(response.StateId) != object.IDLength {
		return nil, fmt.Errorf(
			"repository state ID must be %d bytes, got %d",
			object.IDLength,
			len(response.StateId),
		)
	}
	if err := validateRefName(response.DefaultBookmark); err != nil {
		return nil, fmt.Errorf("invalid default bookmark: %w", err)
	}
	if len(response.Refs) > maxRefCount {
		return nil, fmt.Errorf("Ashi advertised more than %d refs", maxRefCount)
	}

	seen := make(map[string]struct{}, len(response.Refs))
	hasDefault := false
	refs := make([]*garamiv1.Ref, 0, len(response.Refs))
	for _, reference := range response.Refs {
		if err := validateRef(reference); err != nil {
			return nil, err
		}
		key := fmt.Sprintf("%d:%s", reference.Kind, reference.Name)
		if _, duplicate := seen[key]; duplicate {
			return nil, fmt.Errorf("Ashi advertised duplicate ref %q", key)
		}
		seen[key] = struct{}{}
		hasDefault = hasDefault ||
			(reference.Kind == garamiv1.RefKind_REF_KIND_BOOKMARK &&
				reference.Name == response.DefaultBookmark)
		refs = append(refs, proto.Clone(reference).(*garamiv1.Ref))
	}
	if !hasDefault {
		return nil, fmt.Errorf("default bookmark %q was not advertised", response.DefaultBookmark)
	}

	var stateID [object.IDLength]byte
	copy(stateID[:], response.StateId)
	return &Advertisement{
		RepositoryID:       response.RepositoryId,
		ServiceDID:         response.ServiceDid,
		DefaultBookmark:    response.DefaultBookmark,
		StateID:            stateID,
		MaximumObjectBytes: response.MaximumObjectBytes,
		MaximumFetchBytes:  response.MaximumRequestBytes,
		Refs:               refs,
	}, nil
}

func advertisesRef(advertised []*garamiv1.Ref, selected *garamiv1.Ref) bool {
	return slices.ContainsFunc(advertised, func(reference *garamiv1.Ref) bool {
		return proto.Equal(reference, selected)
	})
}

func validateRef(reference *garamiv1.Ref) error {
	if reference == nil {
		return fmt.Errorf("Ashi advertised a missing ref")
	}
	if reference.Kind != garamiv1.RefKind_REF_KIND_BOOKMARK &&
		reference.Kind != garamiv1.RefKind_REF_KIND_TAG {
		return fmt.Errorf("ref %q has invalid kind %s", reference.Name, reference.Kind)
	}
	if err := validateRefName(reference.Name); err != nil {
		return fmt.Errorf("invalid ref name: %w", err)
	}
	_, _, err := targetCommits(reference.Target)
	if err != nil {
		return fmt.Errorf("ref %q: %w", reference.Name, err)
	}
	return nil
}

func validateRefName(name string) error {
	if name == "" {
		return fmt.Errorf("reference name is empty")
	}
	for _, character := range name {
		if unicode.IsControl(character) {
			return fmt.Errorf("reference name contains a control character")
		}
	}
	return nil
}

func targetCommits(target *garamiv1.RefTarget) ([]object.ID, bool, error) {
	if target == nil || len(target.Terms) == 0 || len(target.Terms)%2 == 0 {
		count := 0
		if target != nil {
			count = len(target.Terms)
		}
		return nil, false, fmt.Errorf("ref target must have a nonzero odd term count, got %d", count)
	}
	if len(target.Terms) > maxRefTerms {
		return nil, false, fmt.Errorf("ref target exceeds %d terms", maxRefTerms)
	}
	var commits []object.ID
	absent := false
	for _, term := range target.Terms {
		if term == nil || term.Value == nil {
			return nil, false, fmt.Errorf("ref target contains an empty term")
		}
		switch value := term.Value.(type) {
		case *garamiv1.RefTerm_CommitId:
			id, err := object.ParseID(&garamiv1.ObjectId{
				Kind:   garamiv1.ObjectKind_OBJECT_KIND_COMMIT,
				Digest: value.CommitId,
			})
			if err != nil {
				return nil, false, err
			}
			commits = append(commits, id)
		case *garamiv1.RefTerm_Absent:
			absent = true
		default:
			return nil, false, fmt.Errorf("ref target contains unknown term %T", value)
		}
	}
	return commits, absent, nil
}

func addWithin(current, added, maximum uint64) (uint64, bool) {
	if added > maximum || current > maximum-added {
		return 0, false
	}
	return current + added, true
}

func classifyRPCError(operation string, err error) error {
	if status.Code(err) == codes.Aborted {
		return fmt.Errorf("%s: %w: %v", operation, ErrStale, err)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

type repositoryRPC interface {
	Negotiate(context.Context, *garamiv1.NegotiateRequest) (*garamiv1.NegotiateResponse, error)
	Fetch(context.Context) (fetchStream, error)
}

type fetchStream interface {
	Send(*garamiv1.FetchRequest) error
	Recv() (*garamiv1.FetchResponse, error)
	CloseSend() error
}

type generatedRPC struct {
	client garamiv1.RepositoryClient
}

func (rpc generatedRPC) Negotiate(
	ctx context.Context,
	request *garamiv1.NegotiateRequest,
) (*garamiv1.NegotiateResponse, error) {
	return rpc.client.Negotiate(
		ctx,
		request,
		grpc.MaxCallRecvMsgSize(grpcMessageLimit),
		grpc.MaxCallSendMsgSize(grpcMessageLimit),
	)
}

func (rpc generatedRPC) Fetch(ctx context.Context) (fetchStream, error) {
	return rpc.client.Fetch(
		ctx,
		grpc.MaxCallRecvMsgSize(grpcMessageLimit),
		grpc.MaxCallSendMsgSize(grpcMessageLimit),
	)
}
