package telegram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/bin"
	gotdpool "github.com/gotd/td/pool"
	"github.com/gotd/td/rpc"
	gotd "github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// Attachment is derived directly from fresh MTProto message metadata. Access
// hashes and file references are account credentials and must not reach clients.
type Attachment struct {
	Identity   MediaIdentity
	GroupID    string
	MessageID  int64
	Name, Type string
	Voice      bool
	DC         int
	Location   tg.InputFileLocationClass
	Facts      MediaFacts
}

// MediaFacts are the descriptive metadata Telegram sends with media. None of
// it is a credential. A re-uploaded file gets a new identity, so these facts
// (and the tiny stripped thumbnail) are what can still show a likely duplicate.
type MediaFacts struct {
	Mime       string `json:"mime,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	// Origin is the forwarded or saved-from source: "<peer id>:<message id>",
	// or "<peer id>" when Telegram names no message.
	Origin string `json:"origin,omitempty"`
	Thumb  []byte `json:"thumb,omitempty"` // stripped JPEG thumbnail, a few hundred bytes
}

func forwardOrigin(header tg.MessageFwdHeader, ok bool) string {
	if !ok {
		return ""
	}
	peer, post := header.FromID, header.ChannelPost
	if peer == nil {
		peer, post = header.SavedFromPeer, header.SavedFromMsgID
	}
	id := ""
	switch p := peer.(type) {
	case *tg.PeerChannel:
		id = strconv.FormatInt(-1000000000000-p.ChannelID, 10)
	case *tg.PeerChat:
		id = strconv.FormatInt(-p.ChatID, 10)
	case *tg.PeerUser:
		id = strconv.FormatInt(p.UserID, 10)
	default:
		return ""
	}
	if post > 0 {
		return id + ":" + strconv.Itoa(post)
	}
	return id
}

func strippedThumb(sizes []tg.PhotoSizeClass) []byte {
	for _, size := range sizes {
		if v, ok := size.(*tg.PhotoStrippedSize); ok && len(v.Bytes) > 0 && len(v.Bytes) <= 4096 {
			return append([]byte(nil), v.Bytes...)
		}
	}
	return nil
}

var ErrNoMedia = errors.New("Telegram message has no downloadable photo or document")

// FilterKey uses the public settings names. A voice message remains audio in
// the library but has its own subscription switch; wire identity is unchanged.
func (a Attachment) FilterKey() string {
	switch a.Type {
	case "photo":
		return "photos"
	case "video":
		return "videos"
	case "audio":
		if a.Voice {
			return "voice"
		}
		return "audio"
	case "gif":
		return "gifs"
	case "sticker":
		return "stickers"
	default:
		return "files"
	}
}

// messageMedia is the photo or document a message carries, in its link
// preview included.
func messageMedia(message *tg.Message) (photo *tg.Photo, doc *tg.Document) {
	switch media := message.Media.(type) {
	case *tg.MessageMediaDocument:
		doc, _ = media.Document.(*tg.Document)
	case *tg.MessageMediaPhoto:
		photo, _ = media.Photo.(*tg.Photo)
	case *tg.MessageMediaWebPage:
		if page, ok := media.Webpage.(*tg.WebPage); ok {
			doc, _ = page.Document.(*tg.Document)
			photo, _ = page.Photo.(*tg.Photo)
		}
	}
	return photo, doc
}

func MessageAttachment(message *tg.Message) (Attachment, error) {
	if message == nil || message.ID <= 0 {
		return Attachment{}, ErrNoMedia
	}
	a := Attachment{MessageID: int64(message.ID)}
	switch peer := message.PeerID.(type) {
	case *tg.PeerChannel:
		a.GroupID = strconv.FormatInt(-1000000000000-peer.ChannelID, 10)
	case *tg.PeerChat:
		a.GroupID = strconv.FormatInt(-peer.ChatID, 10)
	case *tg.PeerUser:
		a.GroupID = strconv.FormatInt(peer.UserID, 10)
	default:
		return Attachment{}, ErrNoMedia
	}
	photo, doc := messageMedia(message)
	if doc != nil {
		a.Identity = MediaIdentity{Kind: "document", ID: strconv.FormatInt(doc.ID, 10), Size: doc.Size}
		a.DC = doc.DCID
		a.Location = doc.AsInputDocumentFileLocation("")
		a.Type = "document"
		mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(doc.MimeType, ";", 2)[0]))
		switch {
		case mediaType == "image/gif":
			a.Type = "gif"
		case mediaType == "application/x-tgsticker":
			a.Type = "sticker"
		case strings.HasPrefix(mediaType, "image/"):
			a.Type = "photo"
		case strings.HasPrefix(mediaType, "video/"):
			a.Type = "video"
		case strings.HasPrefix(mediaType, "audio/"):
			a.Type = "audio"
		}
		a.Facts.Mime = mediaType
		a.Facts.Thumb = strippedThumb(doc.Thumbs)
		animated, sticker, video, audio, voice := false, false, false, false, false
		for _, attr := range doc.Attributes {
			switch v := attr.(type) {
			case *tg.DocumentAttributeFilename:
				a.Name = v.FileName
			case *tg.DocumentAttributeImageSize:
				a.Facts.Width, a.Facts.Height = v.W, v.H
			case *tg.DocumentAttributeVideo:
				video = true
				a.Facts.Width, a.Facts.Height = v.W, v.H
				a.Facts.DurationMs = int64(v.Duration * 1000)
			case *tg.DocumentAttributeAudio:
				audio = true
				voice = voice || v.Voice
				if a.Facts.DurationMs == 0 {
					a.Facts.DurationMs = int64(v.Duration) * 1000
				}
			case *tg.DocumentAttributeAnimated:
				animated = true
			case *tg.DocumentAttributeSticker:
				sticker = true
			}
		}
		// Attribute order must not change the policy. Video stickers and GIFs
		// keep their dedicated switch even though their underlying file is video.
		switch {
		case sticker || a.Type == "sticker":
			a.Type = "sticker"
		case animated || a.Type == "gif":
			a.Type = "gif"
		case voice:
			a.Type, a.Voice = "audio", true
		case video:
			a.Type = "video"
		case audio:
			a.Type = "audio"
		}
		if a.Name == "" {
			ext := ".bin"
			if list, _ := mime.ExtensionsByType(doc.MimeType); len(list) > 0 {
				ext = list[0]
			}
			a.Name = "document_" + a.Identity.ID + ext
		}
	} else if photo != nil {
		var size int64
		var variant string
		var width, height int
		for _, s := range photo.Sizes {
			var n int64
			var name string
			var w, h int
			switch v := s.(type) {
			case *tg.PhotoSize:
				n = int64(v.Size)
				name, w, h = v.Type, v.W, v.H
			case *tg.PhotoSizeProgressive:
				for _, bytes := range v.Sizes {
					if int64(bytes) > n {
						n = int64(bytes)
					}
				}
				name, w, h = v.Type, v.W, v.H
			}
			if n > size {
				size = n
				variant = name
				width, height = w, h
			}
		}
		if size <= 0 || variant == "" {
			return Attachment{}, ErrNoMedia
		}
		a.Identity = MediaIdentity{Kind: "photo", ID: strconv.FormatInt(photo.ID, 10), Size: size}
		a.Name = "photo_" + a.Identity.ID + ".jpg"
		a.Type = "photo"
		a.Facts = MediaFacts{Mime: "image/jpeg", Width: width, Height: height, Thumb: strippedThumb(photo.Sizes)}
		a.DC = photo.DCID
		a.Location = &tg.InputPhotoFileLocation{ID: photo.ID, AccessHash: photo.AccessHash, FileReference: photo.FileReference, ThumbSize: variant}
	} else {
		return Attachment{}, ErrNoMedia
	}
	if !a.Identity.Valid() || a.DC <= 0 {
		return Attachment{}, fmt.Errorf("invalid Telegram media metadata")
	}
	if a.Facts.DurationMs < 0 {
		a.Facts.DurationMs = 0
	}
	a.Facts.Origin = forwardOrigin(message.GetFwdFrom())
	return a, nil
}

type MediaDownloader interface {
	DownloadMedia(context.Context, Attachment, io.Writer) error
}

// AttachmentClient binds one fresh file reference to its stable identity.
// Library dedup decides whether this transport is needed at all.
type AttachmentClient struct {
	Source MediaDownloader
	Media  Attachment
}

func (c AttachmentClient) Download(ctx context.Context, id MediaIdentity, w io.Writer) error {
	if c.Source == nil {
		return errors.New("Telegram media transport unavailable")
	}
	if id.Key() != c.Media.Identity.Key() {
		return errors.New("Telegram attachment identity mismatch")
	}
	return c.Source.DownloadMedia(ctx, c.Media, w)
}

func (c *GotdClient) DownloadMedia(ctx context.Context, a Attachment, w io.Writer) error {
	if c == nil || c.client == nil || a.Location == nil || a.DC <= 0 {
		return errors.New("invalid Telegram download request")
	}
	// Per-chunk verification is opt-in (TGDL_VERIFY_CHUNKS=1): it makes the
	// library request 128 KiB hash-sized parts instead of 1 MiB ones, and
	// Telegram rate-limits download requests by count, so it cut throughput
	// about eightfold. MTProto already authenticates every response.
	//
	// When enabled: Telegram keeps no chunk hashes for some files and can
	// refuse them in the middle of a transfer. Remember such a file so its
	// next attempt streams without per-chunk verification. The refusal is a
	// property of the chat (seen on whole channels), so the chat is remembered
	// too and its later files skip the wasted first try.
	key, chat := a.Identity.Key(), "chat:"+a.GroupID
	_, plainFile := c.unverified.Load(key)
	_, plainChat := c.unverified.Load(chat)
	verify := verifyChunks && !plainFile && !plainChat
	tuned := c.threads != nil && c.guard != nil && !verify && a.Identity.Size > downloadPartSize
	// Several parts of one file at once; a FLOOD_WAIT meanwhile halves the
	// account's threads for its next files.
	threads, floods := 1, uint64(0)
	if tuned {
		threads, floods = c.threads.threads(), c.guard.floods.Load()
	}
	err := downloadMedia(ctx, guardedClient{c.client, c}, a, w, verify, threads)
	if tuned {
		if flooded := c.guard.floods.Load() != floods; flooded || err == nil {
			c.threads.record(flooded)
		}
	}
	if err != nil && hashesUnavailable(err) {
		c.unverified.Store(key, struct{}{})
		if a.GroupID != "" {
			c.unverified.Store(chat, struct{}{})
		}
	}
	return err
}

// guardedClient serves downloads from long-lived connection pools, one per
// datacenter and shared by every worker of the account, behind the account's
// flood guard. Opening a pool per file meant a new MTProto connection (and,
// for other datacenters, a new authorization export) for every download and
// let pools tear each other's requests down ("engine forcibly closed").
type guardedClient struct {
	*gotd.Client
	owner *GotdClient
}

// Connections a datacenter pool may open; each carries one request at a time.
const downloadPoolConnections = 12

// FileDC is the library's file pool of a datacenter (#149): it connects to
// Telegram's media-only addresses, where downloads are neither held to a few
// MiB/s per account nor answered with FLOOD_WAITs, keeps a few part requests
// in flight on each of fewer connections (which media servers close less
// often), uses the primary session for the home DC and follows FILE_MIGRATE.
// Its requests already pass the account's flood guard (a client middleware).
//
// strict (download route "media") keeps every request on the media-only
// addresses: no route watching, no fallback to the regular pools.
func (c guardedClient) FileDC(ctx context.Context, dc int, strict bool) (gotd.CloseInvoker, error) {
	if strict {
		inv, err := c.Client.FileDC(ctx, dc)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errNoRouteFallback, err)
		}
		return sharedInvoker{pool: keepOpen{inv}, gate: c.owner.guard, slots: c.owner.requestSlots(0, dc, fileDCConnections*fileDCConnRequests)}, nil
	}
	route := c.owner.mediaRoute(dc)
	if route.useRegular() {
		return nil, errMediaRouteDown
	}
	inv, err := c.Client.FileDC(ctx, dc)
	if err != nil {
		return nil, err
	}
	return sharedInvoker{pool: keepOpen{inv}, gate: c.owner.guard, slots: c.owner.requestSlots(0, dc, fileDCConnections*fileDCConnRequests),
		route: route, regular: func() (gotd.CloseInvoker, error) { return c.regular(ctx, dc) }}, nil
}

// regular is the account's own pool of dc on the regular addresses.
func (c guardedClient) regular(ctx context.Context, dc int) (gotd.CloseInvoker, error) {
	if dc == c.Config().ThisDC {
		// DC() transfers authorization to another datacenter. Exporting it
		// back to the current one is rejected with DC_ID_INVALID; Pool()
		// reuses the authenticated primary session for this case.
		return c.Pool(1)
	}
	return c.DC(ctx, dc, 1)
}

var errMediaRouteDown = errors.New("Telegram's media-only addresses are not answering this account")

// The library opens a file pool without connecting, so a network that
// blocks the media-only addresses shows only as requests that never get an
// answer. mediaRoute watches them per account and datacenter. A try that
// stalls counts against the route only when nothing at all came back on it
// since the try started: a slow line still answers other parts, and media
// servers closing connections under load is normal (those requests are just
// sent again). After mediaRouteFailures such tries the account downloads from
// that datacenter through its regular pools for mediaRouteRest, including
// the files already running. Until its first answer a try gets
// mediaFirstAnswerTimeout instead of requestStallTimeout.
var (
	mediaFirstAnswerTimeout = 2 * time.Minute
	mediaRouteFailures      = 2
	mediaRouteRest          = 30 * time.Minute
)

type mediaRoute struct {
	mu                   sync.Mutex
	lastAnswer, lastTrip time.Time
	failures             int
	regularUntil         time.Time
}

func (r *mediaRoute) useRegular() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Now().Before(r.regularUntil)
}

func (r *mediaRoute) timeout() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastAnswer.After(r.lastTrip) {
		return requestStallTimeout
	}
	return min(mediaFirstAnswerTimeout, requestStallTimeout)
}

// record notes the result of a try that started at start; it reports
// whether the route just went down.
func (r *mediaRoute) record(err error, start time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, rpcAnswer := tgerr.As(err); err == nil || rpcAnswer {
		// Any answer, a refusal included, shows the route works.
		r.lastAnswer, r.failures = time.Now(), 0
		return false
	}
	if !errors.Is(err, errRequestStalled) || r.lastAnswer.After(start) || !start.After(r.lastTrip) {
		return false
	}
	if r.failures++; r.failures < mediaRouteFailures {
		return false
	}
	r.failures, r.lastTrip = 0, time.Now()
	r.regularUntil = r.lastTrip.Add(mediaRouteRest)
	return true
}

// keepOpen is a pool the library owns and closes when the client stops.
type keepOpen struct{ tg.Invoker }

func (keepOpen) Close() error { return nil }

func (c guardedClient) Pool(int64) (gotd.CloseInvoker, error) {
	return c.owner.sharedPool(0, func() (gotd.CloseInvoker, error) { return c.Client.Pool(downloadPoolConnections) })
}

func (c guardedClient) DC(ctx context.Context, dc int, _ int64) (gotd.CloseInvoker, error) {
	return c.owner.sharedPool(dc, func() (gotd.CloseInvoker, error) { return c.Client.DC(ctx, dc, downloadPoolConnections) })
}

func (c *GotdClient) sharedPool(dc int, open func() (gotd.CloseInvoker, error)) (gotd.CloseInvoker, error) {
	c.poolMu.Lock()
	defer c.poolMu.Unlock()
	if pool := c.pools[dc]; pool != nil {
		return sharedInvoker{pool: pool, guard: c.guard, gate: c.guard, slots: c.requestSlots(1, dc, downloadPoolConnections)}, nil
	}
	pool, err := open()
	if err != nil {
		return nil, err
	}
	if c.pools == nil {
		c.pools = map[int]gotd.CloseInvoker{}
	}
	c.pools[dc] = pool
	return sharedInvoker{pool: pool, guard: c.guard, gate: c.guard, slots: c.requestSlots(1, dc, downloadPoolConnections)}, nil
}

// sharedInvoker is one download's view of a shared pool: guarded, and Close
// leaves the pool open for the other downloads.
type sharedInvoker struct {
	pool gotd.CloseInvoker
	// guard wraps each request; nil when the pool's own middleware does.
	guard *floodGuard
	// gate: the account's flood gate, waited for before the stall timer.
	gate *floodGuard
	// slots: as many requests as the pools carry at once (nil = no limit).
	slots chan struct{}
	// route and regular: the media-only route of a file pool, and the
	// regular pool its requests move to when that route is down.
	route   *mediaRoute
	regular func() (gotd.CloseInvoker, error)
}

// requestStallTimeout bounds one try of one request once it is on the wire
// (#149). The library already notices dead connections by their pings; this
// catches a request that gets no answer on a connection still alive, which
// used to hold its download at the same percentage with no end. The time a
// request waits for a free connection or for a FLOOD_WAIT to pass is not
// counted, so a slow line or a long queue does not trip it.
var requestStallTimeout = 5 * time.Minute

// errRequestStalled is a try dropped by requestStallTimeout. It wraps
// context.DeadlineExceeded, so part readers ask again as for a timeout.
var errRequestStalled = fmt.Errorf("Telegram did not answer a file request in time: %w", context.DeadlineExceeded)

func (i sharedInvoker) Invoke(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
	if i.route != nil && i.route.useRegular() {
		return i.invokeRegular(ctx, input, output)
	}
	invoked := time.Now()
	call := func() error {
		if i.route != nil && i.route.useRegular() {
			return errMediaRouteDown
		}
		if i.gate != nil {
			if err := i.gate.waitOpen(ctx); err != nil {
				return err
			}
		}
		if i.slots != nil {
			select {
			case i.slots <- struct{}{}:
				defer func() { <-i.slots }()
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		timeout := requestStallTimeout
		if i.route != nil {
			timeout = i.route.timeout()
		}
		started := time.Now()
		tryCtx, stop := i.watch(ctx, timeout)
		var err error
		if i.guard == nil {
			err = i.pool.Invoke(tryCtx, input, output)
		} else {
			err = i.guard.invoke(tryCtx, i.pool, input, output)
		}
		if stalled := stop(); err != nil && stalled && ctx.Err() == nil {
			err = errRequestStalled
		}
		if i.route != nil && ctx.Err() == nil && i.route.record(err, started) {
			return errMediaRouteDown
		}
		return err
	}
	// Telegram drops download connections under load, failing every request
	// in flight on them. Reads are idempotent: ask again on another pooled
	// connection instead of failing the whole file.
	err := retryLostConnection(ctx, call(), call)
	// Every inline try lost its connection while nothing else answered on
	// the route either: a network that resets the media-only addresses.
	if i.route != nil && ctx.Err() == nil && connectionLost(err) && i.route.record(errRequestStalled, invoked) {
		err = errMediaRouteDown
	}
	if errors.Is(err, errMediaRouteDown) || i.route != nil && ctx.Err() == nil && i.route.useRegular() && (errors.Is(err, errRequestStalled) || connectionLost(err)) {
		return i.invokeRegular(ctx, input, output)
	}
	// A wait short enough to sleep through that is still refused after every
	// inline retry is Telegram refusing this file, not the account: the
	// library would retry it forever, closing the account's gate each time
	// and starving every other download. Fail the attempt instead.
	if d, flood := tgerr.AsFloodWait(err); flood && d <= floodSleepThreshold {
		return fmt.Errorf("Telegram kept refusing this file after %d waits (FLOOD_WAIT_%d)", floodInlineRetries+1, int(d.Seconds()))
	}
	return err
}

func (sharedInvoker) Close() error { return nil }

func (i sharedInvoker) invokeRegular(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
	if i.regular == nil {
		return errMediaRouteDown
	}
	pool, err := i.regular()
	if err != nil {
		return err
	}
	return pool.Invoke(ctx, input, output)
}

// watch returns a context for one try that is cancelled once the try has
// been on the wire for timeout. Time the account's flood gate spends closed
// during the try (another request's FLOOD_WAIT, slept through inline) moves
// the deadline on. stop ends the watch and reports whether it fired.
func (i sharedInvoker) watch(ctx context.Context, timeout time.Duration) (context.Context, func() bool) {
	tryCtx, cancel := context.WithCancel(ctx)
	start := time.Now()
	done := make(chan struct{})
	var fired atomic.Bool
	go func() {
		deadline := start.Add(timeout)
		for {
			timer := time.NewTimer(time.Until(deadline))
			select {
			case <-done:
				timer.Stop()
				return
			case <-tryCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if i.gate != nil {
				if until := i.gate.closedUntil(); until.After(start) && until.Add(timeout).After(deadline) {
					deadline = until.Add(timeout)
					continue
				}
			}
			fired.Store(true)
			cancel()
			return
		}
	}()
	return tryCtx, func() bool {
		close(done)
		cancel()
		return fired.Load()
	}
}

var (
	connectionRetries    = 6
	connectionRetryDelay = 250 * time.Millisecond
)

// retryLostConnection repeats an idempotent request whose previous try (err)
// died with its connection, backing off while the connection is replaced.
func retryLostConnection(ctx context.Context, err error, again func() error) error {
	for try := 0; try < connectionRetries && connectionLost(err) && ctx.Err() == nil; try++ {
		timer := time.NewTimer(connectionRetryDelay << min(try, 5))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		err = again()
	}
	return err
}

// connectionLost reports a request that died with its connection rather than
// being answered by Telegram.
func connectionLost(err error) bool {
	if err == nil {
		return false
	}
	// ErrResultLost: the connection closed after Telegram acknowledged the
	// request but before the answer came; file reads are safe to repeat.
	for _, lost := range []error{io.EOF, io.ErrUnexpectedEOF, net.ErrClosed, gotdpool.ErrConnDead, rpc.ErrEngineClosed, rpc.ErrResultLost} {
		if errors.Is(err, lost) {
			return true
		}
	}
	text := err.Error()
	for _, mark := range []string{"engine forcibly closed", "engine was closed", "connection dead", "broken pipe", "connection reset"} {
		if strings.Contains(text, mark) {
			return true
		}
	}
	return false
}

const downloadPartSize = 1024 * 1024

// verifyChunks turns on per-chunk hash verification (see DownloadMedia).
var verifyChunks = os.Getenv("TGDL_VERIFY_CHUNKS") == "1"

// ReadEnv takes the variables again, for those the startup file sets.
func ReadEnv() {
	maxDownloadThreads = downloadThreadsFromEnv(os.Getenv("TGDL_DOWNLOAD_THREADS"))
	verifyChunks = os.Getenv("TGDL_VERIFY_CHUNKS") == "1"
	routeEnv = normalRoute(os.Getenv("TGDL_FILE_DC"))
}

// Download routes (Settings → Downloads, download.route; #149):
//   - auto: Telegram's media-only file addresses, moving an account to its
//     regular pools for a while when they stop answering (mediaRoute);
//   - media: the media-only addresses only, never the regular ones;
//   - regular: the account's own pools on the regular addresses, as before
//     3.21.1 (limited by Telegram to a few MiB/s per account).
//
// TGDL_FILE_DC=regular|media|auto overrides the setting.
const (
	RouteAuto    = "auto"
	RouteMedia   = "media"
	RouteRegular = "regular"
)

var (
	routeSetting atomic.Value // string
	routeEnv     = normalRoute(os.Getenv("TGDL_FILE_DC"))
)

func normalRoute(value string) string {
	switch value = strings.ToLower(strings.TrimSpace(value)); value {
	case RouteAuto, RouteMedia, RouteRegular:
		return value
	}
	return ""
}

// ValidRoute reports whether value names a download route.
func ValidRoute(value string) bool { return normalRoute(value) == value && value != "" }

// SetDownloadRoute applies download.route to the downloads started from now
// on; an unknown value means auto.
func SetDownloadRoute(value string) { routeSetting.Store(normalRoute(value)) }

// DownloadRoute is the route downloads starting now use.
func DownloadRoute() string { return downloadRoute() }

func downloadRoute() string {
	if routeEnv != "" {
		return routeEnv
	}
	if value, _ := routeSetting.Load().(string); value != "" {
		return value
	}
	return RouteAuto
}

var errNoRouteFallback = errors.New("media-only download route")

type fileDCClient interface {
	FileDC(context.Context, int, bool) (gotd.CloseInvoker, error)
}

type downloadClient interface {
	Config() tg.Config
	Pool(int64) (gotd.CloseInvoker, error)
	DC(context.Context, int, int64) (gotd.CloseInvoker, error)
}

// downloadMedia writes the attachment to w. Without per-chunk verification, a
// file of more than one part is fetched with up to threads parts in flight.
func downloadMedia(ctx context.Context, client downloadClient, a Attachment, w io.Writer, verify bool, threads int) error {
	pool, err := openDownloadPool(ctx, client, a.DC)
	if err != nil {
		return err
	}
	defer pool.Close()
	if !verify && threads > 1 && a.Identity.Size > downloadPartSize {
		return fetchParallel(ctx, tg.NewClient(pool), a.Location, a.Identity.Size, threads, w)
	}
	if !verify {
		_, err = downloader.NewDownloader().WithPartSize(downloadPartSize).Download(tg.NewClient(pool), a.Location).Stream(ctx, w)
		return err
	}
	// When the refusal comes before any byte was written, fall back at once;
	// otherwise the caller's retry uses the unverified path from the start.
	counted := &countingWriter{w: w}
	_, err = downloader.NewDownloader().WithPartSize(downloadPartSize).Download(tg.NewClient(pool), a.Location).WithVerify(true).Stream(ctx, counted)
	if err != nil && counted.n == 0 && hashesUnavailable(err) && ctx.Err() == nil {
		_, err = downloader.NewDownloader().WithPartSize(downloadPartSize).Download(tg.NewClient(pool), a.Location).Stream(ctx, w)
	}
	return err
}

// openDownloadPool is the pool the parts of a file in dc are asked from.
func openDownloadPool(ctx context.Context, client downloadClient, dc int) (gotd.CloseInvoker, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if files, ok := client.(fileDCClient); ok && downloadRoute() != RouteRegular {
		pool, err := files.FileDC(ctx, dc, downloadRoute() == RouteMedia)
		if err == nil || ctx.Err() != nil || errors.Is(err, errNoRouteFallback) {
			return pool, err
		}
		// The media-only pool could not be opened, or its route is resting
		// after failing: use the regular one.
	}
	if dc == client.Config().ThisDC {
		// DC() transfers authorization to another datacenter. Exporting it
		// back to the current one is rejected with DC_ID_INVALID; Pool()
		// reuses the authenticated primary session for this case.
		return client.Pool(1)
	}
	return client.DC(ctx, dc, 1)
}

// FilePartSize is the size of every part of a file but the last.
const FilePartSize = downloadPartSize

// FilePart reads one part of a file, for playing it without downloading it.
func (c *GotdClient) FilePart(ctx context.Context, a Attachment, index int64) ([]byte, error) {
	if c == nil || c.client == nil || a.Location == nil || a.DC <= 0 || index < 0 {
		return nil, errors.New("invalid Telegram download request")
	}
	return filePart(ctx, guardedClient{c.client, c}, a, index)
}

func filePart(ctx context.Context, client downloadClient, a Attachment, index int64) ([]byte, error) {
	pool, err := openDownloadPool(ctx, client, a.DC)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	return fetchPart(ctx, tg.NewClient(pool), a.Location, index*downloadPartSize)
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func hashesUnavailable(err error) bool {
	return tgerr.Is(err, "VOLUME_LOC_NOT_FOUND") && strings.Contains(err.Error(), "get hashes")
}

// Transient reports a request that failed with its connection, or got no
// answer in time while the connection was being replaced ("wait for
// reconnect: context deadline exceeded"), rather than one Telegram refused:
// asking again shortly is likely to work.
func Transient(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) && !errors.Is(err, rpc.ErrResultLost) {
		return false
	}
	return connectionLost(err) || errors.Is(err, context.DeadlineExceeded) || partTimeout(context.Background(), err)
}
