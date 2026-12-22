package agent

// Schedules are five-field cron expressions. One with no CRON_TZ= prefix runs
// on the server's clock (UTC in the containers), so a schedule being saved is
// pinned to the user's zone first.

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"
	"unicode"

	robfig "github.com/robfig/cron/v3"
)

var scheduleParser = robfig.NewParser(robfig.Minute | robfig.Hour | robfig.Dom | robfig.Month | robfig.Dow)

func hasZonePrefix(schedule string) bool {
	return strings.HasPrefix(schedule, "CRON_TZ=") || strings.HasPrefix(schedule, "TZ=")
}

// ParseSchedule parses a schedule, with or without a zone prefix.
func ParseSchedule(schedule string) (robfig.Schedule, error) {
	// The parser panics on a zone prefix with nothing after it.
	if hasZonePrefix(schedule) && !strings.Contains(schedule, " ") {
		return nil, errors.New("a time zone prefix needs a cron expression after it")
	}
	return scheduleParser.Parse(schedule)
}

// ZonedSchedule adds zone to a schedule that names none of its own.
func ZonedSchedule(schedule, zone string) string {
	schedule = strings.TrimSpace(schedule)
	if schedule == "" || zone == "" || hasZonePrefix(schedule) {
		return schedule
	}
	return "CRON_TZ=" + zone + " " + schedule
}

// ValidTimeZone reports whether name is an IANA zone that can go in a schedule.
func ValidTimeZone(name string) bool {
	if name == "" || name == "Local" || len(name) > 64 || strings.ContainsFunc(name, unicode.IsSpace) {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// userZone is the user's time zone, or "" when it is not known.
func (a *Agent) userZone(ctx context.Context) string {
	if a.Store == nil {
		return ""
	}
	zone, err := a.Store.UserTimeZone(ctx)
	if err != nil {
		log.Printf("time zone: %v", err)
	}
	if !ValidTimeZone(zone) {
		return ""
	}
	return zone
}

// inZone returns t in the named zone, or in UTC when the zone is unknown.
func inZone(t time.Time, zone string) time.Time {
	if loc, err := time.LoadLocation(zone); zone != "" && err == nil {
		return t.In(loc)
	}
	return t.UTC()
}
