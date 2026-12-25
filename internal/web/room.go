package web

import (
	"context"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/httpcache"
)

const (
	// roomLogEvery spaces the log lines about the cache's volume.
	roomLogEvery = time.Hour
	// roomLogWait is how long the first line waits for the entries to be
	// counted before it looks again.
	roomLogWait = 10 * time.Second
	// fillSlots is the share of the volume's file slots that must be free for
	// the filler to add a title's page.
	fillSlots = 0.12
)

// RoomMeter measures the volume the saved pages and stored answers share.
type RoomMeter interface {
	// Room returns what the volume holds and has left.
	Room() (httpcache.Room, error)
}

// UseRoom sets what measures the volume. Without it the filler adds pages
// whatever room there is, and none of it is logged.
func (s *Server) UseRoom(meter RoomMeter) { s.room = meter }

// slotsShort reports whether too few file slots are free for a new title's
// page. A volume that cannot be measured is not short.
func (s *Server) slotsShort() bool {
	if s.room == nil {
		return false
	}
	room, err := s.room.Room()
	return err == nil && room.Short(fillSlots)
}

// RunRoomLog logs what the volume holds once its entries are counted, and
// then every hour until ctx ends.
func (s *Server) RunRoomLog(ctx context.Context) {
	if s.room == nil {
		return
	}
	for {
		rest := roomLogWait
		if s.logRoom() {
			rest = roomLogEvery
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(rest):
		}
	}
}

// logRoom logs what the volume holds, by kind. It reports false while the
// entries are still to be counted.
func (s *Server) logRoom() bool {
	room, err := s.room.Room()
	if err != nil {
		s.log.Warn("cache volume not measured", "err", err)
		return true
	}
	if room.Answers < 0 {
		return false
	}
	places, people, titles := s.savedKinds()
	used := int64(room.Slots - room.FreeSlots) //nolint:gosec // A volume has far fewer slots than an int64 holds.
	s.log.Info("cache volume", "slots", room.Slots, "slots_free", room.FreeSlots,
		"bytes", room.Bytes, "bytes_free", room.FreeBytes, "answers", room.Answers,
		"place_pages", places, "person_pages", people, "title_pages", titles,
		"other_files", used-room.Answers-int64(places+people+titles))
	placed, other, waiting := s.wanted.totals()
	s.log.Info("titles refused to crawlers", "placed", placed, "other", other, "waiting", waiting)
	return true
}

// savedKinds counts the saved pages by what they are about.
func (s *Server) savedKinds() (places, people, titles int) {
	if s.pages == nil {
		return 0, 0, 0
	}
	for _, page := range s.pages.All() {
		switch {
		case placeAddress(page.Path):
			places++
		case strings.HasPrefix(page.Path, "/people/"):
			people++
		default:
			titles++
		}
	}
	return places, people, titles
}
