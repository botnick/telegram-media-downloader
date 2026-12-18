package telegram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	gotdpool "github.com/gotd/td/pool"
	"github.com/gotd/td/rpc"
	gotd "github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// #149: requests that died with a media connection are asked again.
func TestConnectionLostRecognisesLibraryErrors(t *testing.T) {
	for _, err := range []error{
		fmt.Errorf("invoke pool: %w", gotdpool.ErrConnDead),
		fmt.Errorf("rpcDoRequest: %w", rpc.ErrEngineClosed),
		fmt.Errorf("rpcDoRequest: engine forcibly closed: %w: %w", rpc.ErrResultLost, context.Canceled),
		fmt.Errorf("read: %w", io.EOF),
	} {
		if !connectionLost(err) || !Transient(err) {
			t.Fatalf("not treated as a lost connection: %v", err)
		}
	}
	for _, err := range []error{nil, errors.New("FILE_REFERENCE_EXPIRED"), context.Canceled} {
		if connectionLost(err) || Transient(err) {
			t.Fatalf("treated as a lost connection: %v", err)
		}
	}
	if !Transient(fmt.Errorf("wait for reconnect: %w", context.DeadlineExceeded)) {
		t.Fatal("reconnect timeout is not transient")
	}
}

// A request that goes quiet on the wire is dropped after the stall timeout
// and the part asked again, instead of holding the download forever.
func TestStalledRequestIsAskedAgain(t *testing.T) {
	defer setStallTimeout(20 * time.Millisecond)()
	data := testFile(3*downloadPartSize + 7)
	var calls atomic.Int32
	inv := sharedInvoker{pool: keepOpen{partInvoker(data, func(ctx context.Context, offset int64) error {
		if offset == downloadPartSize && calls.Add(1) == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})}, slots: make(chan struct{}, 16)}
	var out bytes.Buffer
	if err := fetchParallel(context.Background(), tg.NewClient(inv), &tg.InputDocumentFileLocation{}, int64(len(data)), 4, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) || calls.Load() != 2 {
		t.Fatalf("stalled part not recovered: calls=%d", calls.Load())
	}
}

// Waiting for a free connection is not counted as a stall: a long queue on
// a slow line must not drop requests that never went out.
func TestQueuedRequestsDoNotTripStallTimeout(t *testing.T) {
	defer setStallTimeout(60 * time.Millisecond)()
	data := testFile(8*downloadPartSize - 5) // a short last part ends the file
	var calls atomic.Int32
	inv := sharedInvoker{pool: keepOpen{partInvoker(data, func(ctx context.Context, _ int64) error {
		calls.Add(1)
		select {
		case <-time.After(25 * time.Millisecond):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})}, slots: make(chan struct{}, 1)}
	var out bytes.Buffer
	// 8 parts through one slot: the last waits ~175 ms, well past the timeout.
	if err := fetchParallel(context.Background(), tg.NewClient(inv), &tg.InputDocumentFileLocation{}, int64(len(data)), 8, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) || calls.Load() != 8 {
		t.Fatalf("queued requests were dropped: calls=%d", calls.Load())
	}
}

// A closed flood gate is waited out before the stall timer starts.
func TestFloodGateWaitDoesNotTripStallTimeout(t *testing.T) {
	defer setStallTimeout(30 * time.Millisecond)()
	gate := newFloodGuard()
	gate.until = time.Now().Add(80 * time.Millisecond)
	var calls atomic.Int32
	inv := sharedInvoker{pool: keepOpen{partInvoker([]byte("x"), func(context.Context, int64) error { calls.Add(1); return nil })}, gate: gate}
	if _, err := tg.NewClient(inv).UploadGetFile(context.Background(), &tg.UploadGetFileRequest{Location: &tg.InputDocumentFileLocation{}, Limit: downloadPartSize}); err != nil || calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func setStallTimeout(d time.Duration) func() {
	old := requestStallTimeout
	requestStallTimeout = d
	return func() { requestStallTimeout = old }
}

// partInvoker serves upload.getFile from data after before(offset) allows it.
func partInvoker(data []byte, before func(context.Context, int64) error) invokerFunc {
	return func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		req, ok := in.(*tg.UploadGetFileRequest)
		if !ok {
			return errors.New("unexpected RPC")
		}
		if err := before(ctx, req.Offset); err != nil {
			return err
		}
		start := min(req.Offset, int64(len(data)))
		end := min(start+int64(req.Limit), int64(len(data)))
		out.(*tg.UploadFileBox).File = &tg.UploadFile{Type: &tg.StorageFileMp4{}, Bytes: data[start:end]}
		return nil
	}
}

type fileDCTestClient struct {
	downloadTestClient
	fileDC  []int
	pool    tg.Invoker
	refused error
	strict  bool
}

func (c *fileDCTestClient) FileDC(_ context.Context, dc int, strict bool) (gotd.CloseInvoker, error) {
	c.fileDC = append(c.fileDC, dc)
	c.strict = strict
	if c.refused != nil && strict {
		return nil, fmt.Errorf("%w: %w", errNoRouteFallback, c.refused)
	}
	if c.refused != nil {
		return nil, c.refused
	}
	return sharedInvoker{pool: keepOpen{c.pool}}, nil
}

// A media-only pool that cannot be opened falls back to the regular pools.
func TestDownloadFallsBackWhenFileDCUnavailable(t *testing.T) {
	p := &downloadTestPool{data: []byte("regular fallback")}
	c := &fileDCTestClient{downloadTestClient: downloadTestClient{pool: p}, refused: errors.New("no media-only addresses")}
	var out bytes.Buffer
	a := Attachment{DC: 2, Location: &tg.InputPeerPhotoFileLocation{Peer: &tg.InputPeerSelf{}, PhotoID: 42}}
	if err := downloadMedia(context.Background(), c, a, &out, false, 4); err != nil {
		t.Fatal(err)
	}
	if len(c.fileDC) != 1 || c.exports != 1 || out.String() != "regular fallback" || !p.closed {
		t.Fatalf("fileDC=%v exports=%d out=%q", c.fileDC, c.exports, out.String())
	}
}

// Downloads go through the library's media-only file pool of the file's DC
// (home DC included); TGDL_FILE_DC=regular keeps the account's own pools.
func TestDownloadUsesFileDCUnlessRegular(t *testing.T) {
	oldEnv := routeEnv
	routeEnv = "" // TGDL_FILE_DC in the test environment must not decide
	defer func() { routeEnv = oldEnv }()
	a := Attachment{DC: 2, Location: &tg.InputPeerPhotoFileLocation{Peer: &tg.InputPeerSelf{}, PhotoID: 42}}
	for _, dc := range []int{5, 2} {
		a.DC = dc
		p := &downloadTestPool{data: []byte("media-only transfer")}
		c := &fileDCTestClient{pool: p}
		var out bytes.Buffer
		if err := downloadMedia(context.Background(), c, a, &out, false, 4); err != nil {
			t.Fatal(err)
		}
		if out.String() != "media-only transfer" || len(c.fileDC) != 1 || c.fileDC[0] != dc || c.exports != 0 || c.target != 0 {
			t.Fatalf("dc=%d fileDC=%v exports=%d target=%d", dc, c.fileDC, c.exports, c.target)
		}
	}
	SetDownloadRoute(RouteRegular)
	defer SetDownloadRoute("")
	p := &downloadTestPool{data: []byte("regular transfer")}
	c := &fileDCTestClient{downloadTestClient: downloadTestClient{pool: p}}
	var out bytes.Buffer
	a.DC = 2
	if err := downloadMedia(context.Background(), c, a, &out, false, 4); err != nil {
		t.Fatal(err)
	}
	if len(c.fileDC) != 0 || c.exports != 1 || out.String() != "regular transfer" {
		t.Fatalf("regular path not used: fileDC=%v exports=%d", c.fileDC, c.exports)
	}
}

// The file pool's invoker retries a request lost with its connection even
// though it carries no guard of its own (the client middleware guards it).
func TestUnguardedSharedInvokerRetriesLostConnection(t *testing.T) {
	oldDelay := connectionRetryDelay
	connectionRetryDelay = time.Millisecond
	defer func() { connectionRetryDelay = oldDelay }()
	var calls atomic.Int32
	inv := sharedInvoker{pool: keepOpen{invokerFunc(func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		if calls.Add(1) < 3 {
			return fmt.Errorf("engine forcibly closed: %w: %w", rpc.ErrResultLost, context.Canceled)
		}
		out.(*tg.UploadFileBox).File = &tg.UploadFile{Type: &tg.StorageFileJpeg{}, Bytes: []byte("ok")}
		return nil
	})}}
	res, err := tg.NewClient(inv).UploadGetFile(context.Background(), &tg.UploadGetFileRequest{Location: &tg.InputDocumentFileLocation{}, Limit: downloadPartSize})
	if err != nil || calls.Load() != 3 || string(res.(*tg.UploadFile).Bytes) != "ok" {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

type invokerFunc func(context.Context, bin.Encoder, bin.Decoder) error

func (f invokerFunc) Invoke(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
	return f(ctx, in, out)
}

func setMediaRoute(first, rest time.Duration) func() {
	oldFirst, oldRest := mediaFirstAnswerTimeout, mediaRouteRest
	mediaFirstAnswerTimeout, mediaRouteRest = first, rest
	return func() { mediaFirstAnswerTimeout, mediaRouteRest = oldFirst, oldRest }
}

// A network that swallows the media-only addresses: the file in progress
// moves to the regular pool and finishes, and the route rests.
func TestBlockedMediaRouteMovesRunningFileToRegularPool(t *testing.T) {
	defer setMediaRoute(20*time.Millisecond, time.Hour)()
	data := testFile(3*downloadPartSize + 11)
	var media, regular atomic.Int32
	blackhole := partInvoker(data, func(ctx context.Context, _ int64) error {
		media.Add(1)
		<-ctx.Done()
		return ctx.Err()
	})
	working := partInvoker(data, func(context.Context, int64) error { regular.Add(1); return nil })
	route := &mediaRoute{}
	inv := sharedInvoker{pool: keepOpen{blackhole}, slots: make(chan struct{}, 16), route: route,
		regular: func() (gotd.CloseInvoker, error) { return sharedInvoker{pool: keepOpen{working}}, nil }}
	var out bytes.Buffer
	start := time.Now()
	if err := fetchParallel(context.Background(), tg.NewClient(inv), &tg.InputDocumentFileLocation{}, int64(len(data)), 4, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) || regular.Load() != 4 || !route.useRegular() {
		t.Fatalf("media=%d regular=%d resting=%v", media.Load(), regular.Load(), route.useRegular())
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("fallback took %s", elapsed)
	}
	// While the route rests, requests go straight to the regular pool.
	before := media.Load()
	if _, err := tg.NewClient(inv).UploadGetFile(context.Background(), &tg.UploadGetFileRequest{Location: &tg.InputDocumentFileLocation{}, Limit: downloadPartSize}); err != nil || media.Load() != before {
		t.Fatalf("resting route still used: err=%v media=%d->%d", err, before, media.Load())
	}
}

// The route comes back after its rest and gets the first-answer timeout
// again; refusals and dropped connections are not failures, and a stall
// counts only when nothing came back on the route since its try started.
func TestMediaRouteRestsAndRecovers(t *testing.T) {
	defer setMediaRoute(time.Second, 30*time.Millisecond)()
	r := &mediaRoute{}
	if r.timeout() != time.Second {
		t.Fatal("first try did not get the first-answer timeout")
	}
	r.record(nil, time.Now())
	if r.timeout() != requestStallTimeout {
		t.Fatal("answered route kept the short timeout")
	}
	for range 10 {
		if r.record(tgerr.New(400, "FILE_REFERENCE_EXPIRED"), time.Now()) || r.record(fmt.Errorf("x: %w: %w", rpc.ErrResultLost, context.Canceled), time.Now()) {
			t.Fatal("a refusal or a dropped connection took the route down")
		}
	}
	// A slow line: these tries stalled, but another part answered meanwhile.
	early := time.Now()
	time.Sleep(time.Millisecond)
	r.record(nil, time.Now())
	if r.record(errRequestStalled, early) || r.record(errRequestStalled, early) {
		t.Fatal("stalls on a route that kept answering took it down")
	}
	time.Sleep(time.Millisecond)
	if r.record(errRequestStalled, time.Now()) || !r.record(errRequestStalled, time.Now()) || !r.useRegular() {
		t.Fatal("route did not go down after two silent stalls")
	}
	// Tries that started before the trip do not extend the rest.
	until := r.regularUntil
	r.record(errRequestStalled, early)
	r.record(errRequestStalled, early)
	if r.regularUntil != until {
		t.Fatal("stale tries extended the rest")
	}
	time.Sleep(40 * time.Millisecond)
	if r.useRegular() || r.timeout() != time.Second {
		t.Fatal("route did not come back with the first-answer timeout")
	}
}

// A healthy media route whose server keeps closing connections (results
// lost in batches of four) stays on the media route and finishes the file.
func TestConnectionDropsDoNotTakeHealthyRouteDown(t *testing.T) {
	oldDelay := connectionRetryDelay
	connectionRetryDelay = time.Millisecond
	defer func() { connectionRetryDelay = oldDelay }()
	defer setMediaRoute(time.Second, time.Hour)()
	data := testFile(12*downloadPartSize + 3)
	var calls, regular atomic.Int32
	route := &mediaRoute{}
	inv := sharedInvoker{pool: keepOpen{partInvoker(data, func(context.Context, int64) error {
		if n := calls.Add(1); n%3 != 0 {
			return fmt.Errorf("rpcDoRequest: engine forcibly closed: %w: %w", rpc.ErrResultLost, context.Canceled)
		}
		return nil
	})}, slots: make(chan struct{}, 16), route: route,
		regular: func() (gotd.CloseInvoker, error) {
			regular.Add(1)
			return nil, errors.New("regular pool must not be used")
		}}
	var out bytes.Buffer
	if err := fetchParallel(context.Background(), tg.NewClient(inv), &tg.InputDocumentFileLocation{}, int64(len(data)), 4, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) || regular.Load() != 0 || route.useRegular() {
		t.Fatalf("regular=%d resting=%v", regular.Load(), route.useRegular())
	}
}

// New downloads skip a resting route and use the regular pools.
func TestDownloadSkipsRestingMediaRoute(t *testing.T) {
	p := &downloadTestPool{data: []byte("regular while resting")}
	c := &fileDCTestClient{downloadTestClient: downloadTestClient{pool: p}, refused: errMediaRouteDown}
	var out bytes.Buffer
	a := Attachment{DC: 5, Location: &tg.InputPeerPhotoFileLocation{Peer: &tg.InputPeerSelf{}, PhotoID: 42}}
	if err := downloadMedia(context.Background(), c, a, &out, false, 4); err != nil || out.String() != "regular while resting" || c.target != 5 {
		t.Fatalf("err=%v out=%q target=%d", err, out.String(), c.target)
	}
}

// Time the flood gate is closed during a try moves its stall deadline on.
func TestStallDeadlineWaitsOutFloodGateClosedDuringTry(t *testing.T) {
	defer setStallTimeout(50 * time.Millisecond)()
	gate := newFloodGuard()
	inv := sharedInvoker{pool: keepOpen{partInvoker([]byte("x"), func(ctx context.Context, _ int64) error {
		gate.close(70*time.Millisecond - floodGateMargin) // another request's FLOOD_WAIT
		select {
		case <-time.After(100 * time.Millisecond): // slept through, then answered
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})}, gate: gate}
	if _, err := tg.NewClient(inv).UploadGetFile(context.Background(), &tg.UploadGetFileRequest{Location: &tg.InputDocumentFileLocation{}, Limit: downloadPartSize}); err != nil {
		t.Fatalf("try dropped while the gate was closed: %v", err)
	}
}

// A network that resets every media-only connection (each try lost, nothing
// answered on the route) takes the route down too, and the file finishes
// on the regular pool.
func TestResetMediaRouteMovesFileToRegularPool(t *testing.T) {
	oldDelay := connectionRetryDelay
	connectionRetryDelay = time.Millisecond
	defer func() { connectionRetryDelay = oldDelay }()
	defer setMediaRoute(time.Second, time.Hour)()
	data := testFile(2*downloadPartSize + 9)
	reset := partInvoker(data, func(context.Context, int64) error {
		return fmt.Errorf("read: %w", io.EOF)
	})
	route := &mediaRoute{}
	inv := sharedInvoker{pool: keepOpen{reset}, slots: make(chan struct{}, 16), route: route,
		regular: func() (gotd.CloseInvoker, error) {
			return sharedInvoker{pool: keepOpen{partInvoker(data, func(context.Context, int64) error { return nil })}}, nil
		}}
	var out bytes.Buffer
	if err := fetchParallel(context.Background(), tg.NewClient(inv), &tg.InputDocumentFileLocation{}, int64(len(data)), 4, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) || !route.useRegular() {
		t.Fatalf("resting=%v", route.useRegular())
	}
}

// download.route: media never falls back, regular never touches FileDC,
// auto (and unknown values) uses FileDC with fallback.
func TestDownloadRouteSetting(t *testing.T) {
	oldEnv := routeEnv
	routeEnv = "" // TGDL_FILE_DC in the test environment must not decide
	defer func() { routeEnv = oldEnv }()
	defer SetDownloadRoute("")
	a := Attachment{DC: 2, Location: &tg.InputPeerPhotoFileLocation{Peer: &tg.InputPeerSelf{}, PhotoID: 42}}
	refused := errors.New("media-only addresses unreachable")

	SetDownloadRoute(RouteMedia)
	c := &fileDCTestClient{downloadTestClient: downloadTestClient{pool: &downloadTestPool{data: []byte("x")}}, refused: refused}
	var out bytes.Buffer
	if err := downloadMedia(context.Background(), c, a, &out, false, 4); !errors.Is(err, refused) || !c.strict || c.exports != 0 {
		t.Fatalf("media route fell back: err=%v strict=%v exports=%d", err, c.strict, c.exports)
	}

	for _, value := range []string{RouteAuto, "bogus", ""} {
		SetDownloadRoute(value)
		c = &fileDCTestClient{downloadTestClient: downloadTestClient{pool: &downloadTestPool{data: []byte("x")}}, refused: refused}
		out.Reset()
		if err := downloadMedia(context.Background(), c, a, &out, false, 4); err != nil || c.strict || len(c.fileDC) != 1 || c.exports != 1 {
			t.Fatalf("route %q: err=%v strict=%v fileDC=%v exports=%d", value, err, c.strict, c.fileDC, c.exports)
		}
	}
	if !ValidRoute(RouteAuto) || !ValidRoute(RouteMedia) || !ValidRoute(RouteRegular) || ValidRoute("Auto") || ValidRoute("") {
		t.Fatal("ValidRoute")
	}
}
