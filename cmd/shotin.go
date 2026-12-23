package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/shotin"
	"github.com/dcadolph/cinatlas/internal/shotin/gather"
)

const (
	// defaultShotInFile is where the shot-in data lives, from the repo root.
	defaultShotInFile = "internal/shotin/shotin.jsonl.gz"
	// shotInCategoriesFile names the list of categories and their places in
	// the work folder.
	shotInCategoriesFile = "categories.tsv"
	// shotInSkippedFile names the list of articles left out in the work
	// folder.
	shotInSkippedFile = "skipped.tsv"
)

// runShotIn rebuilds the shot-in data from Wikipedia and Wikidata, reporting
// progress on stderr and the counts on stdout.
func runShotIn(ctx context.Context, args []string) int {
	var opt options
	fs := newFlagSet("shotin", &opt)
	work := fs.String("work", "", "folder that keeps each stage's answers, empty for a fresh start")
	out := fs.String("out", defaultShotInFile, "data file to write")
	if err := fs.Parse(args); err != nil {
		return CodeUsage
	}
	if *work == "" {
		fmt.Fprintln(os.Stderr, "cinatlas shotin: name a work folder with --work")
		return CodeUsage
	}
	result, err := gather.Run(ctx, gather.Config{
		Dir: *work, Progress: func(line string) { fmt.Fprintln(os.Stderr, line) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas shotin:", err)
		return CodeError
	}
	var data bytes.Buffer
	err = shotin.Write(&data, result.Header, result.Titles)
	if err == nil {
		_, err = shotin.NewIndex(bytes.NewReader(data.Bytes()))
	}
	files := []struct {
		path string
		raw  []byte
	}{
		{filepath.Join(*work, shotInCategoriesFile), categoryTable(result.Categories)},
		{filepath.Join(*work, shotInSkippedFile), skippedTable(result.Skipped)},
		{*out, data.Bytes()},
	}
	for _, f := range files {
		if err == nil {
			err = os.WriteFile(f.path, f.raw, 0o644) //nolint:gosec // Public data.
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas shotin:", err)
		return CodeError
	}
	unplaced, pairs := 0, 0
	for _, c := range result.Categories {
		if c.Members == 0 {
			unplaced++
		}
	}
	for _, t := range result.Titles {
		pairs += len(t.Sources)
	}
	_, err = fmt.Fprintf(os.Stdout, "categories: %d\nwithout a place or an article: %d\nplaces: %d\ntitles: %d\n"+
		"title and category pairs: %d\narticles left out: %d\nbytes: %d\n", len(result.Categories), unplaced,
		len(result.Header.Places), len(result.Titles), pairs, len(result.Skipped), data.Len())
	return outputCode(err)
}

// categoryTable lists the categories as tab-separated text, one a line.
func categoryTable(rows []gather.Row) []byte {
	var b strings.Builder
	b.WriteString("category\titem\tplace\thow\tmembers\n")
	for _, r := range rows {
		b.WriteString(strings.Join([]string{r.Category, r.Item, r.Place, r.How, strconv.Itoa(r.Members)}, "\t") + "\n")
	}
	return []byte(b.String())
}

// skippedTable lists the articles left out as tab-separated text, one a line.
func skippedTable(rows []gather.Skipped) []byte {
	var b strings.Builder
	b.WriteString("article\titem\twhy\n")
	for _, r := range rows {
		b.WriteString(strings.Join([]string{r.Page, r.Item, r.Why}, "\t") + "\n")
	}
	return []byte(b.String())
}
