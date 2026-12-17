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

// A part whose request goes quiet is dropped and asked again instead of
// holding the download forever.
func TestFetchPartRetriesStalledRequest(t *testing.T) {
	old := partStallTimeout
	partStallTimeout = 20 * time.Millisecond
	defer func() { partStallTimeout = old }()
	data := testFile(3*downloadPartSize + 7)
	server := &stallServer{partServer: partServer{data: data, failAt: -1}, stallOffset: downloadPartSize}
	var out bytes.Buffer
	if err := fetchParallel(context.Background(), server, &tg.InputDocumentFileLocation{}, int64(len(data)), 4, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) || server.stalls.Load() != 2 { // the stalled try and the one that answered
		t.Fatalf("stalled part not recovered: stalls=%d equal=%v", server.stalls.Load(), bytes.Equal(out.Bytes(), data))
	}
}

type stallServer struct {
	partServer
	stallOffset int64
	stalls      atomic.Int32
}

func (s *stallServer) UploadGetFile(ctx context.Context, req *tg.UploadGetFileRequest) (tg.UploadFileClass, error) {
	if req.Offset == s.stallOffset && s.stalls.Add(1) == 1 {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.partServer.UploadGetFile(ctx, req)
}

type fileDCTestClient struct {
	downloadTestClient
	fileDC  []int
	pool    tg.Invoker
	refused error
}

func (c *fileDCTestClient) FileDC(_ context.Context, dc int) (gotd.CloseInvoker, error) {
	c.fileDC = append(c.fileDC, dc)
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
	regularFileDC = true
	defer func() { regularFileDC = false }()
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
