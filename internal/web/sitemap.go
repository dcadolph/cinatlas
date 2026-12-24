package web

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// sitemapSize caps the addresses one sitemap file lists.
	sitemapSize = 10_000
	// sitemapNS is the XML namespace of a sitemap.
	sitemapNS = "http://www.sitemaps.org/schemas/sitemap/0.9"
	// sitemapMaxAge lets the edge keep a sitemap for an hour.
	sitemapMaxAge = "public, max-age=3600"
)

// mainPages are the pages the sitemap lists besides the saved ones. After
// dark is never among them.
var mainPages = []string{"/", "/play", "/place", "/near", "/doubles", "/person"}

// sitemapEntry is one address in a sitemap, or one file in a sitemap index.
type sitemapEntry struct {
	// Loc is the full address.
	Loc string `xml:"loc"`
	// LastMod is the day the page was last built, empty when not known.
	LastMod string `xml:"lastmod,omitempty"`
}

// urlSet is one sitemap file.
type urlSet struct {
	// XMLName is the root element.
	XMLName xml.Name `xml:"urlset"`
	// NS is the sitemap namespace.
	NS string `xml:"xmlns,attr"`
	// URLs lists the pages.
	URLs []sitemapEntry `xml:"url"`
}

// sitemapIndex lists the sitemap files when there is more than one.
type sitemapIndex struct {
	// XMLName is the root element.
	XMLName xml.Name `xml:"sitemapindex"`
	// NS is the sitemap namespace.
	NS string `xml:"xmlns,attr"`
	// Sitemaps lists the files.
	Sitemaps []sitemapEntry `xml:"sitemap"`
}

// sitemapEntries lists every address search engines may have: the main pages
// and the saved ones, which are the pages known to be whole, less any of a
// title TMDB lacks or at a path robots.txt closes.
func (s *Server) sitemapEntries() []sitemapEntry {
	var out []sitemapEntry
	for _, path := range mainPages {
		out = append(out, sitemapEntry{Loc: siteURL + path})
	}
	if s.pages == nil {
		return out
	}
	for _, page := range s.pages.All() {
		if s.tmdb.Lacks(page.Key) || barredPath(page.Path) {
			continue
		}
		out = append(out, sitemapEntry{Loc: siteURL + page.Path, LastMod: page.Built.UTC().Format(time.DateOnly)})
	}
	return out
}

// sitemapPart returns the nth file's entries, counting from 1, empty when
// there is no such file.
func sitemapPart(entries []sitemapEntry, n int) []sitemapEntry {
	if n < 1 || n > sitemapParts(len(entries)) {
		return nil
	}
	return entries[(n-1)*sitemapSize : min(n*sitemapSize, len(entries))]
}

// sitemapParts returns how many files hold count addresses.
func sitemapParts(count int) int {
	return (count + sitemapSize - 1) / sitemapSize
}

// handleSitemap serves the sitemap, or an index of its files once one file
// cannot hold every address.
func (s *Server) handleSitemap(w http.ResponseWriter, _ *http.Request) {
	entries := s.sitemapEntries()
	parts := sitemapParts(len(entries))
	if parts == 1 {
		s.writeXML(w, urlSet{NS: sitemapNS, URLs: entries})
		return
	}
	index := sitemapIndex{NS: sitemapNS}
	for n := range parts {
		index.Sitemaps = append(index.Sitemaps, sitemapEntry{Loc: fmt.Sprintf("%s/sitemap/%d.xml", siteURL, n+1)})
	}
	s.writeXML(w, index)
}

// handleSitemapPart serves one numbered file of a split sitemap.
func (s *Server) handleSitemapPart(w http.ResponseWriter, r *http.Request) {
	name, isXML := strings.CutSuffix(r.PathValue("file"), ".xml")
	n, err := strconv.Atoi(name)
	part := sitemapPart(s.sitemapEntries(), n)
	if err != nil || !isXML || len(part) == 0 {
		s.handleNotFound(w, r)
		return
	}
	s.writeXML(w, urlSet{NS: sitemapNS, URLs: part})
}

// writeXML writes v as the XML body of a successful response.
func (s *Server) writeXML(w http.ResponseWriter, v any) {
	raw, err := xml.Marshal(v)
	if err != nil {
		s.log.Error("xml marshal failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", sitemapMaxAge)
	_, _ = w.Write(append([]byte(xml.Header), raw...))
}
