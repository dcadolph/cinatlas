package cmd

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/web"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// defaultPromptsFile is where the prompt pools live, from the repo root.
const defaultPromptsFile = "internal/web/prompts.toml"

// runPrompts fills the home page prompt pools from live data and writes them
// to the pools file, reporting each candidate on stderr and the pool sizes on
// stdout.
func runPrompts(ctx context.Context, args []string) int {
	var opt options
	fs := newFlagSet("prompts", &opt)
	out := fs.String("out", defaultPromptsFile, "pools file to write")
	_, code, ok := parseArgs(fs, &opt, args)
	if !ok {
		return code
	}
	log := logutil.New(opt.LogLevel)
	ctx = logutil.WithLogger(ctx, log)

	httpClient, direct := newHTTPClients(opt)
	client, code := loadTMDB(httpClient, opt.Region)
	if code != CodeOK {
		return code
	}
	locator, atlas := newLocator(httpClient, direct, client)
	if err := atlas.Load(); err != nil {
		log.Warn("atlas load failed", "err", err)
	}
	server, err := web.New(client, locator, nil, log)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas prompts:", err)
		return CodeError
	}
	server.UseCountries(wikidata.New(wikidata.WithHTTPClient(httpClient)))
	raw, sizes, err := server.BuildPromptPools(ctx, func(line string) {
		fmt.Fprintln(os.Stderr, line)
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas prompts:", err)
		return CodeError
	}
	if err := wikibulk.WriteFile(*out, raw); err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas prompts:", err)
		return CodeError
	}
	keys := make([]string, 0, len(sizes))
	for key := range sizes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, err := fmt.Fprintf(os.Stdout, "%s: %d\n", key, sizes[key]); err != nil {
			return outputCode(err)
		}
	}
	return CodeOK
}
