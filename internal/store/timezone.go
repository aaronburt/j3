package store

import (
	"context"
	"errors"
)

// The user's time zone is kept apart from the runtime config: the browser
// reports it on every load, and saving the config would also pin the provider
// keys seeded from the environment.
const (
	timeZoneChoiceKey   = "time_zone_choice"
	timeZoneDetectedKey = "time_zone_detected"
)

// TimeZones returns the zone the user picked and the one their browser last
// reported. Either is empty when unset.
func (s *Store) TimeZones(ctx context.Context) (choice, detected string, err error) {
	read := func(key string) (string, error) {
		v, _, err := s.GetSetting(ctx, key)
		if errors.Is(err, ErrNotFound) {
			return "", nil
		}
		return string(v), err
	}
	if choice, err = read(timeZoneChoiceKey); err != nil {
		return "", "", err
	}
	if detected, err = read(timeZoneDetectedKey); err != nil {
		return "", "", err
	}
	return choice, detected, nil
}

// UserTimeZone is the zone to read the user's times in, or "" when unknown.
func (s *Store) UserTimeZone(ctx context.Context) (string, error) {
	choice, detected, err := s.TimeZones(ctx)
	if choice != "" {
		return choice, err
	}
	return detected, err
}

// SetTimeZoneChoice stores the user's pick; "" goes back to the browser's zone.
func (s *Store) SetTimeZoneChoice(ctx context.Context, zone string) error {
	return s.SetSetting(ctx, timeZoneChoiceKey, []byte(zone), false)
}

func (s *Store) SetDetectedTimeZone(ctx context.Context, zone string) error {
	return s.SetSetting(ctx, timeZoneDetectedKey, []byte(zone), false)
}
