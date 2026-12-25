package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/web"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// promptHistoryFile names the record of each day's home prompts in the cache
// directory. Its extension keeps the response cache's sweep away from it.
const promptHistoryFile = "prompts.history"

// pagesFolder names the folder of pages saved for crawlers in the cache
// directory. The response cache's sweep reads only the files beside it.
const pagesFolder = "pages"

// cardsFolder names the folder of link pictures in the cache directory.
const cardsFolder = "cards"

// runServe starts the cinatlas website and opens it in the browser when
// running locally. A PORT environment variable, the convention on hosting
// platforms, switches the default to all interfaces and skips the browser.
func runServe(ctx context.Context, args []string) int {
	var opt options
	fs := newFlagSet("serve", &opt)
	defaultAddr := "127.0.0.1:8878"
	hosted := os.Getenv("PORT") != ""
	if hosted {
		defaultAddr = ":" + os.Getenv("PORT")
	}
	addr := fs.String("addr", defaultAddr, "listen address")
	_, code, ok := parseArgs(fs, &opt, args)
	if !ok {
		return code
	}
	log := logutil.New(opt.LogLevel)
	ctx, stop := signal.NotifyContext(logutil.WithLogger(ctx, log), os.Interrupt, syscall.SIGTERM)
	defer stop()

	httpClient, direct := newHTTPClients(opt)
	client, code := loadTMDB(httpClient, opt.Region)
	if code != CodeOK {
		return code
	}
	locator, atlas := newLocator(httpClient, direct, client)
	if err := atlas.Load(); err != nil {
		log.Warn("atlas load failed", "err", err)
	} else if built := atlas.Built(); !built.IsZero() {
		log.Info("atlas loaded", "built", built.Format(time.RFC3339))
	}
	go atlas.Run(ctx, wikidata.AtlasRefreshEvery)
	server, err := web.New(client, locator, loadDDTD(opt, log), log)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas serve:", err)
		return CodeError
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas serve:", err)
		return CodeError
	}
	siteURL := "http://" + listener.Addr().String()
	log.Info("cinatlas serving", "url", siteURL)
	if !hosted {
		openBrowser(ctx, siteURL)
	}
	secret := os.Getenv("CINATLAS_ORIGIN_SECRET")
	if hosted && secret == "" {
		log.Warn("origin secret not set: the host answers direct requests")
	}
	places := wikidata.New(wikidata.WithHTTPClient(httpClient))
	server.UseCountries(places)
	server.UsePlacePoints(places)
	server.UsePlaceNester(places)
	server.UseDrops(atlas)
	server.UsePlaceAudit(atlas)
	server.UseNamesakes(atlas)
	server.UsePlaceAddresses(atlas)
	server.UsePlaceDirectory(atlas)
	server.UseNear(atlas)
	server.UsePlaceCounter(atlas)
	server.UseTitlePlacer(atlas)
	server.UseTitleKeeper(atlas)
	if dir := cacheDir(); dir != "" {
		if meter, ok := httpClient.Transport.(web.RoomMeter); ok {
			server.UseRoom(meter)
		}
		if err := server.UsePromptHistory(filepath.Join(dir, promptHistoryFile)); err != nil {
			log.Warn("prompt history load failed", "err", err)
		}
		if err := server.UsePageStore(filepath.Join(dir, pagesFolder)); err != nil {
			log.Warn("saved pages load failed", "err", err)
		}
		if err := server.UseCardStore(filepath.Join(dir, cardsFolder)); err != nil {
			log.Warn("link pictures load failed", "err", err)
		}
	}
	go server.RunShelves(ctx)
	go server.RunPlaceCards(ctx)
	if hosted {
		go server.RunPrompts(ctx)
		go server.Warm(ctx, cacheTTL()/2)
		go server.FillPages(ctx, atlas)
		go server.RunRoomLog(ctx)
		go server.RunGameLog(ctx)
	}
	// Behind the origin secret every request came through the edge proxy, so
	// its word on the visitor's address holds.
	crawlers := web.NewCrawlCount()
	go crawlers.Run(ctx, log)
	handler := web.RequireOrigin(secret, crawlers.Count(
		web.LimitVisitors(secret != "", server.NoteVisits(server.Routes()))))
	if err := serveUntil(ctx, listener, handler); err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas serve:", err)
		return CodeError
	}
	return CodeOK
}

const (
	// headerWait is how long a connection has to send a request's headers.
	headerWait = 5 * time.Second
	// idleWait is how long a kept connection may sit between requests.
	idleWait = 2 * time.Minute
	// headerMaxBytes caps a request's headers.
	headerMaxBytes = 64 << 10
	// stopWait is how long requests in hand have to finish once the site is
	// told to stop. The host ends the process 5 seconds after its signal.
	stopWait = 4 * time.Second
)

// serveUntil answers requests on listener until ctx ends, then takes no new
// ones and lets those in hand finish within stopWait. A whole request has no
// read limit, since one that passes ends the page still being drawn for it.
func serveUntil(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: headerWait,
		IdleTimeout:       idleWait,
		MaxHeaderBytes:    headerMaxBytes,
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	logutil.FromContext(ctx).Info("cinatlas stopping")
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopWait)
	defer cancel()
	if err := server.Shutdown(stopCtx); err != nil {
		return errors.Join(err, server.Close())
	}
	return nil
}

// openBrowser opens the URL in the platform browser, best effort.
func openBrowser(ctx context.Context, url string) {
	log := logutil.FromContext(ctx)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Debug("browser open failed", "err", err)
	}
}
