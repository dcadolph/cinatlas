package family

import (
	"encoding/base64"
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestEncodeDecodeRoundTrip checks that a profile survives the share-link codec and
// that a zero version is stamped with the current schema version.
func TestEncodeDecodeRoundTrip(t *testing.T) {
	t.Parallel()
	in := Profile{
		Name: "weeknight crew",
		Members: []Member{
			{Name: "Sam", Ceiling: "PG", HardVetoes: []string{"animal-death"}},
			{Name: "Alex", SoftVetoes: []string{"Musical"}, Favorites: []Favorite{{ID: 31, Name: "Tom Hanks"}}},
			{
				Name:      "Jo",
				Directors: []Favorite{{ID: 50, Name: "Greta Gerwig"}},
				Genres:    []string{"Comedy", "Animation"},
			},
		},
	}
	encoded, err := EncodeProfile(in)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := DecodeProfile(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	in.Version = SchemaVersion
	if diff := cmp.Diff(in, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestEncodeProfile checks encode-side validation.
func TestEncodeProfile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want    error
		Profile Profile
	}{{ // Test 0: A profile without members is rejected.
		Profile: Profile{Name: "empty"},
		Want:    ErrNoMembers,
	}, { // Test 1: A minimal valid profile encodes.
		Profile: Profile{Members: []Member{{Name: "Sam"}}},
		Want:    nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			_, err := EncodeProfile(test.Profile)
			if !errors.Is(err, test.Want) {
				t.Errorf("got error %v, want %v", err, test.Want)
			}
		})
	}
}

// TestDecodeProfile checks each decode failure mode.
func TestDecodeProfile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want error
		In   string
	}{{ // Test 0: Invalid base64 is a decode error.
		In:   "!!!not-base64!!!",
		Want: ErrDecode,
	}, { // Test 1: Valid base64 holding invalid JSON is a decode error.
		In:   base64.RawURLEncoding.EncodeToString([]byte("not json")),
		Want: ErrDecode,
	}, { // Test 2: An unsupported schema version is rejected.
		In:   base64.RawURLEncoding.EncodeToString([]byte(`{"v":99,"members":[{"name":"Sam"}]}`)),
		Want: ErrVersion,
	}, { // Test 3: A payload without members is rejected.
		In:   base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"members":[]}`)),
		Want: ErrNoMembers,
	}, { // Test 4: A valid payload decodes.
		In:   base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"members":[{"name":"Sam"}]}`)),
		Want: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			_, err := DecodeProfile(test.In)
			if !errors.Is(err, test.Want) {
				t.Errorf("got error %v, want %v", err, test.Want)
			}
		})
	}
}

// TestDecodeProfileRating checks a rating nobody gives is refused, since it
// would limit nothing.
func TestDecodeProfileRating(t *testing.T) {
	t.Parallel()
	for ceiling, ok := range map[string]bool{"": true, "PG": true, "pg13": true, "PG 13": false, "TV-PG": false} {
		raw, err := EncodeProfile(Profile{Version: SchemaVersion, Members: []Member{{Name: "Sam", Ceiling: ceiling}}})
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		if _, err := DecodeProfile(raw); (err == nil) != ok {
			t.Errorf("DecodeProfile with ceiling %q = %v, want accepted %t", ceiling, err, ok)
		}
	}
}
