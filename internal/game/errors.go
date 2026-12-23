package game

import "errors"

// ErrSchedule is returned when a set of days breaks the game's own rules or
// cannot be built from the films at hand.
var ErrSchedule = errors.New("game schedule")
