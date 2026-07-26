package client

import (
	"context"
	"errors"
	"io"
	"testing"

	"golang.org/x/crypto/blake2b"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"tangled.org/core/garami/object"
	garamiv1 "tangled.org/core/garamiprotos/gen/garami/v1"
)

const testRepository = "did:plc:4l243jy3gfzjkzppcxxcbyuu"

func TestSelectiveFetchUsesOneTargetlessPublishedRef(t *testing.T) {
	rpc := newFakeRPC()
	client, err := newWithRPC(rpc, Config{
		TemporaryRoot: t.TempDir(),
		MaximumBytes:  1024,
	})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}

	advertisement, err := client.Negotiate(t.Context(), testRepository)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	selected, err := advertisement.SelectBookmark("")
	if err != nil {
		t.Fatalf("SelectBookmark: %v", err)
	}
	session, err := client.Start(t.Context(), advertisement, selected)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer session.Close()

	fileDigest := blake2b.Sum512([]byte("hello native"))
	fileID := object.ID{
		Kind:   garamiv1.ObjectKind_OBJECT_KIND_FILE,
		Digest: fileDigest,
	}
	rpc.stream.objects[fileID.Key()] = []byte("hello native")
	verified, err := session.FetchObject(fileID)
	if err != nil {
		t.Fatalf("FetchObject: %v", err)
	}
	if verified.ID != fileID {
		t.Fatalf("verified ID = %v, want %v", verified.ID, fileID)
	}
	if err := session.Complete(); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	if len(rpc.stream.requests) != 2 {
		t.Fatalf("request count = %d, want start plus one object", len(rpc.stream.requests))
	}
	start := rpc.stream.requests[0].GetStart()
	if start == nil {
		t.Fatal("first request is not FetchStart")
	}
	if len(start.Refs) != 1 {
		t.Fatalf("selector count = %d, want 1", len(start.Refs))
	}
	if start.Refs[0].Name != "main" || start.Refs[0].Target != nil {
		t.Fatalf("selector = %+v, want targetless main bookmark", start.Refs[0])
	}
	if len(start.KnownRoots) != 0 {
		t.Fatalf("known roots = %v, want none", start.KnownRoots)
	}
	requested, err := object.ParseID(rpc.stream.requests[1].GetMissingObject())
	if err != nil {
		t.Fatalf("parse requested object: %v", err)
	}
	if requested != fileID {
		t.Fatalf("requested object = %v, want %v", requested, fileID)
	}
}

func TestSelectiveFetchAppliesLocalByteCap(t *testing.T) {
	rpc := newFakeRPC()
	client, err := newWithRPC(rpc, Config{
		TemporaryRoot: t.TempDir(),
		MaximumBytes:  3,
	})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}
	advertisement, err := client.Negotiate(t.Context(), testRepository)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	selected, err := advertisement.SelectBookmark("main")
	if err != nil {
		t.Fatalf("SelectBookmark: %v", err)
	}
	session, err := client.Start(t.Context(), advertisement, selected)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer session.Close()

	digest := blake2b.Sum512([]byte("four"))
	id := object.ID{Kind: garamiv1.ObjectKind_OBJECT_KIND_FILE, Digest: digest}
	rpc.stream.objects[id.Key()] = []byte("four")
	if _, err := session.FetchObject(id); err == nil {
		t.Fatal("FetchObject accepted content beyond the local byte cap")
	}
}

func TestNegotiateRequiresSelectiveCapability(t *testing.T) {
	rpc := newFakeRPC()
	rpc.advertisement.Capabilities = []string{"reachability-scoped-fetch"}
	client, err := newWithRPC(rpc, Config{})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}
	if _, err := client.Negotiate(t.Context(), testRepository); err == nil {
		t.Fatal("Negotiate accepted a server without selective fetch")
	}
}

func TestStartRejectsSelectorNotInPinnedAdvertisement(t *testing.T) {
	rpc := newFakeRPC()
	client, err := newWithRPC(rpc, Config{})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}
	advertisement, err := client.Negotiate(t.Context(), testRepository)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	selected, err := advertisement.SelectBookmark("")
	if err != nil {
		t.Fatalf("SelectBookmark: %v", err)
	}
	selected.Ref.Name = "unadvertised"
	if _, err := client.Start(t.Context(), advertisement, selected); err == nil {
		t.Fatal("Start accepted a selector outside the pinned advertisement")
	}
}

func TestCompleteRefusesToFallBackToEagerFetch(t *testing.T) {
	rpc := newFakeRPC()
	client, err := newWithRPC(rpc, Config{})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}
	advertisement, err := client.Negotiate(t.Context(), testRepository)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	selected, err := advertisement.SelectBookmark("")
	if err != nil {
		t.Fatalf("SelectBookmark: %v", err)
	}
	session, err := client.Start(t.Context(), advertisement, selected)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer session.Close()
	if err := session.Complete(); err == nil {
		t.Fatal("Complete accepted a fetch without a selective continuation")
	}
	if rpc.stream.closed {
		t.Fatal("Complete half-closed the stream and selected eager clone mode")
	}
}

func TestAbortedRPCMapsToStaleState(t *testing.T) {
	rpc := newFakeRPC()
	rpc.negotiateErr = status.Error(codes.Aborted, "state changed")
	client, err := newWithRPC(rpc, Config{})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}
	_, err = client.Negotiate(t.Context(), testRepository)
	if !errors.Is(err, ErrStale) {
		t.Fatalf("Negotiate error = %v, want ErrStale", err)
	}
}

func TestCompletedFetchPublishesStateScopedCache(t *testing.T) {
	cacheRoot := t.TempDir()
	body := []byte("cached native object")
	digest := blake2b.Sum512(body)
	id := object.ID{Kind: garamiv1.ObjectKind_OBJECT_KIND_FILE, Digest: digest}

	firstRPC := newFakeRPC()
	firstRPC.stream.objects[id.Key()] = body
	first, err := newWithRPC(firstRPC, Config{
		CacheRoot:    cacheRoot,
		MaximumBytes: 1024,
	})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}
	fetchAndComplete(t, first, id)

	secondRPC := newFakeRPC()
	secondRPC.stream.objects[id.Key()] = body
	second, err := newWithRPC(secondRPC, Config{
		CacheRoot:    cacheRoot,
		MaximumBytes: 1024,
	})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}
	// The first continuation must still go to Ashi to select the selective protocol mode.
	fetchAndComplete(t, second, id)
	if len(secondRPC.stream.requests) != 2 {
		t.Fatalf(
			"second fetch request count = %d, want start plus selective activation",
			len(secondRPC.stream.requests),
		)
	}
}

func TestCacheHitAfterSelectiveActivationAvoidsAnotherObjectRequest(t *testing.T) {
	cacheRoot := t.TempDir()
	cachedBody := []byte("cached")
	cachedDigest := blake2b.Sum512(cachedBody)
	cachedID := object.ID{
		Kind:   garamiv1.ObjectKind_OBJECT_KIND_FILE,
		Digest: cachedDigest,
	}

	firstRPC := newFakeRPC()
	firstRPC.stream.objects[cachedID.Key()] = cachedBody
	first, err := newWithRPC(firstRPC, Config{CacheRoot: cacheRoot})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}
	fetchAndComplete(t, first, cachedID)

	activationBody := []byte("activation")
	activationDigest := blake2b.Sum512(activationBody)
	activationID := object.ID{
		Kind:   garamiv1.ObjectKind_OBJECT_KIND_FILE,
		Digest: activationDigest,
	}
	secondRPC := newFakeRPC()
	secondRPC.stream.objects[activationID.Key()] = activationBody
	second, err := newWithRPC(secondRPC, Config{CacheRoot: cacheRoot})
	if err != nil {
		t.Fatalf("newWithRPC: %v", err)
	}
	advertisement, err := second.Negotiate(t.Context(), testRepository)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	selected, err := advertisement.SelectBookmark("")
	if err != nil {
		t.Fatalf("SelectBookmark: %v", err)
	}
	session, err := second.Start(t.Context(), advertisement, selected)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer session.Close()
	if _, err := session.FetchObject(activationID); err != nil {
		t.Fatalf("activate selective fetch: %v", err)
	}
	if _, err := session.FetchObject(cachedID); err != nil {
		t.Fatalf("read cached object: %v", err)
	}
	if err := session.Complete(); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if len(secondRPC.stream.requests) != 2 {
		t.Fatalf(
			"request count = %d, want start plus activation only",
			len(secondRPC.stream.requests),
		)
	}
}

func fetchAndComplete(t *testing.T, client *Client, id object.ID) {
	t.Helper()
	advertisement, err := client.Negotiate(t.Context(), testRepository)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	selected, err := advertisement.SelectBookmark("")
	if err != nil {
		t.Fatalf("SelectBookmark: %v", err)
	}
	session, err := client.Start(t.Context(), advertisement, selected)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer session.Close()
	if _, err := session.FetchObject(id); err != nil {
		t.Fatalf("FetchObject: %v", err)
	}
	if err := session.Complete(); err != nil {
		t.Fatalf("Complete: %v", err)
	}
}

type fakeRPC struct {
	advertisement *garamiv1.NegotiateResponse
	negotiateErr  error
	stream        *fakeStream
}

func newFakeRPC() *fakeRPC {
	var state [object.IDLength]byte
	for index := range state {
		state[index] = 9
	}
	var commit [object.IDLength]byte
	for index := range commit {
		commit[index] = 1
	}
	main := &garamiv1.Ref{
		Kind: garamiv1.RefKind_REF_KIND_BOOKMARK,
		Name: "main",
		Target: &garamiv1.RefTarget{
			Terms: []*garamiv1.RefTerm{{
				Value: &garamiv1.RefTerm_CommitId{CommitId: commit[:]},
			}},
		},
	}
	return &fakeRPC{
		advertisement: &garamiv1.NegotiateResponse{
			RepositoryId:             testRepository,
			DefaultBookmark:          "main",
			ProtocolVersion:          &garamiv1.ProtocolVersion{Major: 1, Minor: 1},
			ObjectVersion:            &garamiv1.ProtocolVersion{Major: 1, Minor: 0},
			Capabilities:             []string{SelectiveFetchCapability},
			MaximumObjectBytes:       4 * 1024 * 1024,
			MaximumRequestBytes:      8 * 1024 * 1024,
			MaximumConcurrentStreams: 4,
			Refs:                     []*garamiv1.Ref{main},
			StateId:                  state[:],
			ServiceDid:               "did:web:knot.example",
		},
		stream: &fakeStream{
			objects:  make(map[string][]byte),
			complete: &garamiv1.FetchComplete{StateId: state[:], Refs: []*garamiv1.Ref{main}},
		},
	}
}

func (rpc *fakeRPC) Negotiate(
	_ context.Context,
	_ *garamiv1.NegotiateRequest,
) (*garamiv1.NegotiateResponse, error) {
	if rpc.negotiateErr != nil {
		return nil, rpc.negotiateErr
	}
	return proto.Clone(rpc.advertisement).(*garamiv1.NegotiateResponse), nil
}

func (rpc *fakeRPC) Fetch(context.Context) (fetchStream, error) {
	return rpc.stream, nil
}

type fakeStream struct {
	requests  []*garamiv1.FetchRequest
	responses []*garamiv1.FetchResponse
	objects   map[string][]byte
	complete  *garamiv1.FetchComplete
	closed    bool
}

func (stream *fakeStream) Send(request *garamiv1.FetchRequest) error {
	stream.requests = append(stream.requests, proto.Clone(request).(*garamiv1.FetchRequest))
	id := request.GetMissingObject()
	if id == nil {
		return nil
	}
	parsed, err := object.ParseID(id)
	if err != nil {
		return err
	}
	body, ok := stream.objects[parsed.Key()]
	if !ok {
		return status.Error(codes.InvalidArgument, "outside closure")
	}
	stream.responses = append(stream.responses, &garamiv1.FetchResponse{
		Message: &garamiv1.FetchResponse_Object{
			Object: &garamiv1.ObjectChunk{
				ObjectId: id,
				Data:     body,
				End:      true,
			},
		},
	})
	return nil
}

func (stream *fakeStream) Recv() (*garamiv1.FetchResponse, error) {
	if len(stream.responses) != 0 {
		response := stream.responses[0]
		stream.responses = stream.responses[1:]
		return response, nil
	}
	if stream.closed {
		stream.closed = false
		return &garamiv1.FetchResponse{
			Message: &garamiv1.FetchResponse_Complete{
				Complete: proto.Clone(stream.complete).(*garamiv1.FetchComplete),
			},
		}, nil
	}
	return nil, io.EOF
}

func (stream *fakeStream) CloseSend() error {
	stream.closed = true
	return nil
}
