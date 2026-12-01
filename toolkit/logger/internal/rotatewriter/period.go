package rotatewriter

import (
	"errors"
	"path/filepath"
	"strings"
	"time"
)

type periodName struct {
	prefix, suffix, layout string
}

var errFilenameLayout = errors.New("expected one {Ym}, {Ymd}, or {YmdH} in the filename basename (hyphenated forms also supported)")

// ValidateFilename checks the optional calendar placeholder without touching the filesystem.
func ValidateFilename(path string) (calendar bool, err error) {
	name, err := parsePeriodName(path)
	return name.layout != "", err
}

func parsePeriodName(path string) (periodName, error) {
	if !strings.ContainsAny(path, "{}") {
		return periodName{}, nil
	}
	dir, base := filepath.Split(path)
	prefix, rest, opening := strings.Cut(base, "{")
	token, suffix, closing := strings.Cut(rest, "}")
	if !opening || !closing || strings.ContainsAny(dir+prefix+suffix, "{}") {
		return periodName{}, errFilenameLayout
	}
	var layout string
	switch token {
	case "Ym":
		layout = "200601"
	case "Ymd":
		layout = "20060102"
	case "YmdH":
		layout = "2006010215"
	case "Y-m":
		layout = "2006-01"
	case "Y-m-d":
		layout = "2006-01-02"
	case "Y-m-d-H":
		layout = "2006-01-02-15"
	default:
		return periodName{}, errFilenameLayout
	}
	return periodName{prefix, suffix, layout}, nil
}

func (p periodName) filename(period string) string { return p.prefix + period + p.suffix }

func (p periodName) end(period string, loc *time.Location) time.Time {
	wallStart, _ := time.Parse(p.layout, period) // match already validated the period
	var wallEnd time.Time
	switch p.layout {
	case "200601", "2006-01":
		wallEnd = wallStart.AddDate(0, 1, 0)
	case "20060102", "2006-01-02":
		wallEnd = wallStart.AddDate(0, 0, 1)
	default:
		wallEnd = wallStart.Add(time.Hour)
	}
	if loc == time.UTC {
		return wallEnd
	}

	// Find the last interval whose local time falls in this period. A clock
	// change can repeat an hour or cut it short, and can also skip midnight.
	// The surrounding day on either side covers the offsets in the IANA zones.
	var end time.Time
	limit := wallEnd.Add(24 * time.Hour)
	for cursor := wallStart.Add(-24 * time.Hour); cursor.Before(limit); {
		zoned := cursor.In(loc)
		_, offset := zoned.Zone()
		_, next := zoned.ZoneBounds()
		if !next.IsZero() && !next.After(cursor) {
			// Extrapolated zone bounds can end a day early in leap years.
			next = cursor.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		}
		if next.IsZero() || next.After(limit) {
			next = limit
		}
		shift := time.Duration(offset) * time.Second
		start := wallStart.Add(-shift)
		if start.Before(cursor) {
			start = cursor
		}
		stop := wallEnd.Add(-shift)
		if stop.After(next) {
			stop = next
		}
		if start.Before(stop) {
			end = stop
		}
		cursor = next
	}
	if end.IsZero() { // A period skipped entirely could not have been written in this zone.
		return wallEnd.In(loc)
	}
	return end.In(loc)
}

// match accepts only filenames in this calendar series, with an optional
// size-rotation suffix. Periods sort in chronological wall-clock order.
func (p periodName) match(name string) (period, shard string, ok bool) {
	rest, ok := strings.CutPrefix(name, p.prefix)
	if !ok || len(rest) < len(p.layout) {
		return "", "", false
	}
	period, rest = rest[:len(p.layout)], rest[len(p.layout):]
	dt, err := time.Parse(p.layout, period)
	if err != nil || dt.Format(p.layout) != period {
		return "", "", false
	}
	rest, ok = strings.CutPrefix(rest, p.suffix)
	if !ok || rest != "" && rest[0] != '.' {
		return "", "", false
	}
	return period, strings.TrimPrefix(rest, "."), rest != "."
}
