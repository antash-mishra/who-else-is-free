package main

import (
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"time"
)

// Display rules for the shared plan web page and card. They mirror the app's
// formatters in src/utils/eventDisplay.ts and src/utils/dateTime.ts so a plan
// reads the same on the web as in the app. Dates and times come from the
// host-entered event_date/time fields (the host's local wall clock), so no
// timezone conversion is needed.
const (
	shareAgeMin     = 18 // AGE_MIN
	shareAgeMax     = 60 // AGE_MAX, legacy preset bounds
	sharePlanAgeMax = 99 // PLAN_AGE_MAX, the slider's open top ("50+")
	shareInfoSep    = " · "
)

type shareSchedule struct {
	date    time.Time
	hasDate bool
	minutes int
	hasTime bool
	rawDate string
	rawTime string
}

func parseShareSchedule(event *Event) shareSchedule {
	s := shareSchedule{rawDate: strings.TrimSpace(event.EventDate), rawTime: strings.TrimSpace(event.Time)}
	if d, err := time.Parse("2006-01-02", s.rawDate); err == nil {
		s.date, s.hasDate = d, true
	}
	if m, err := parseEventTimeLabel(s.rawTime); err == nil {
		s.minutes, s.hasTime = m, true
	}
	return s
}

func formatShareClock(minutes int, compact bool) string {
	h, m := minutes/60, minutes%60
	period := "AM"
	if h >= 12 {
		period = "PM"
	}
	display := h % 12
	if display == 0 {
		display = 12
	}
	if compact && m == 0 {
		return fmt.Sprintf("%d %s", display, period)
	}
	return fmt.Sprintf("%d:%02d %s", display, m, period)
}

// pageDateTime is "Sun, 14 Dec · 7:00 AM" (the web page and card).
func (s shareSchedule) pageDateTime() string {
	parts := []string{}
	if s.hasDate {
		parts = append(parts, s.date.Format("Mon, 02 Jan"))
	} else if s.rawDate != "" {
		parts = append(parts, s.rawDate)
	}
	if s.hasTime {
		parts = append(parts, formatShareClock(s.minutes, false))
	} else if s.rawTime != "" {
		parts = append(parts, s.rawTime)
	}
	return strings.Join(parts, shareInfoSep)
}

// previewDateTime is "14 Dec, Sun, 7 AM" (og:description): day first, so
// "Sun 14 Dec" is not misread as the weekday of a different date.
func (s shareSchedule) previewDateTime() string {
	date := s.rawDate
	if s.hasDate {
		date = s.date.Format("2 Jan, Mon")
	}
	clock := s.rawTime
	if s.hasTime {
		clock = formatShareClock(s.minutes, true)
	}
	switch {
	case date != "" && clock != "":
		return date + ", " + clock
	case date != "":
		return date
	default:
		return clock
	}
}

// shareLocationName is the place name before the first comma
// (formatEventLocationName).
func shareLocationName(location string) string {
	trimmed := strings.TrimSpace(location)
	if trimmed == "" {
		return ""
	}
	if first := strings.TrimSpace(strings.Split(trimmed, ",")[0]); first != "" {
		return first
	}
	return trimmed
}

func shareEventTypeLabel(groupType string) string {
	if groupType == "Group" {
		return "Group"
	}
	return "1:1"
}

func shareIsAllGender(gender string) bool {
	return strings.EqualFold(strings.TrimSpace(gender), "any")
}

// shareAgeRanges matches Event.MarshalJSON's age_ranges.
func shareAgeRanges(event *Event) []AgeRange {
	ranges := []AgeRange{{event.MinAge, event.MaxAge}}
	if event.AgeSelectionMode != "range" && event.AgeGroupIDs != nil {
		if _, merged, err := normalizeAgeGroups(event.AgeGroupIDs); err == nil {
			ranges = merged
		}
	}
	for i, r := range ranges {
		if r.Min > r.Max {
			ranges[i] = AgeRange{r.Max, r.Min}
		}
	}
	return ranges
}

// formatRangeAgeLabel.
func shareRangeAgeLabel(min, max int) string {
	if max != sharePlanAgeMax {
		return fmt.Sprintf("%d - %d", min, max)
	}
	if min == shareAgeMin {
		return "All ages"
	}
	return fmt.Sprintf("%d+", min)
}

// formatVerboseAgeLabel.
func shareVerboseAgeLabel(r AgeRange) string {
	if r.Min == shareAgeMin && r.Max == shareAgeMax {
		return "All ages"
	}
	if r.Min == r.Max {
		return fmt.Sprintf("%d years", r.Min)
	}
	return fmt.Sprintf("%d to %d years", r.Min, r.Max)
}

// formatCompactAgeLabel.
func shareCompactAgeLabel(r AgeRange) string {
	if r.Min == shareAgeMin && r.Max == shareAgeMax {
		return ""
	}
	if r.Min == r.Max {
		return strconv.Itoa(r.Min)
	}
	return fmt.Sprintf("%d-%d", r.Min, r.Max)
}

// shareAudienceDetailLine is formatEventDetailAudienceLine:
// "Group · All genders · 20 - 35".
func shareAudienceDetailLine(event *Event) string {
	parts := []string{shareEventTypeLabel(event.GroupType)}
	if shareIsAllGender(event.Gender) {
		parts = append(parts, "All genders")
	} else if g := strings.TrimSpace(event.Gender); g != "" {
		parts = append(parts, g)
	}
	var age string
	if event.AgeSelectionMode == "range" {
		age = shareRangeAgeLabel(event.MinAge, event.MaxAge)
	} else {
		labels := []string{}
		for _, r := range shareAgeRanges(event) {
			labels = append(labels, shareVerboseAgeLabel(r))
		}
		age = strings.Join(labels, ", ")
	}
	if age != "" {
		parts = append(parts, age)
	}
	return strings.Join(parts, shareInfoSep)
}

// shareAudienceCardLine is formatEventCardMetaLine: unrestricted gender and
// ages are omitted ("Group plan", "1:1 plan · Female · 20 - 35"). It feeds the
// link preview, read by people without the app, so the type says "plan".
func shareAudienceCardLine(event *Event) string {
	parts := []string{shareEventTypeLabel(event.GroupType) + " plan"}
	if g := strings.TrimSpace(event.Gender); g != "" && !shareIsAllGender(g) {
		parts = append(parts, g)
	}
	var age string
	if event.AgeSelectionMode == "range" {
		if !(event.MinAge == shareAgeMin && event.MaxAge == sharePlanAgeMax) {
			age = shareRangeAgeLabel(event.MinAge, event.MaxAge)
		}
	} else {
		labels := []string{}
		for _, r := range shareAgeRanges(event) {
			if label := shareCompactAgeLabel(r); label != "" {
				labels = append(labels, label)
			}
		}
		age = strings.Join(labels, ", ")
	}
	if age != "" {
		parts = append(parts, age)
	}
	return strings.Join(parts, shareInfoSep)
}

// shareAudienceStatement is the plain-language restriction shown on the page
// ("This plan is for women aged 20–35"), or "" when anyone can join. The web
// cannot know the viewer, so it is a statement, not a block.
func shareAudienceStatement(event *Event) string {
	who := ""
	gender := strings.TrimSpace(event.Gender)
	switch {
	case gender == "" || shareIsAllGender(gender):
	case strings.EqualFold(gender, "female"):
		who = "women"
	case strings.EqualFold(gender, "male"):
		who = "men"
	default:
		who = strings.ToLower(gender)
	}

	ages := ""
	if event.AgeSelectionMode == "range" {
		switch {
		case event.MinAge == shareAgeMin && event.MaxAge == sharePlanAgeMax:
		case event.MaxAge == sharePlanAgeMax:
			ages = fmt.Sprintf("%d+", event.MinAge)
		default:
			ages = fmt.Sprintf("%d–%d", event.MinAge, event.MaxAge)
		}
	} else {
		labels := []string{}
		for _, r := range shareAgeRanges(event) {
			switch {
			case r.Min == shareAgeMin && r.Max == shareAgeMax:
			case r.Min == r.Max:
				labels = append(labels, strconv.Itoa(r.Min))
			default:
				labels = append(labels, fmt.Sprintf("%d–%d", r.Min, r.Max))
			}
		}
		ages = strings.Join(labels, ", ")
	}

	if who == "" && ages == "" {
		return ""
	}
	if who == "" {
		who = "people"
	}
	if ages == "" {
		return "This plan is for " + who
	}
	return "This plan is for " + who + " aged " + ages
}

// shareCardVersion changes whenever anything drawn on the preview card
// changes. Link previews are cached per image URL, so it is appended as ?v=
// (and keys the on-disk card cache). Events have no updated_at column, so a
// content hash stands in for an update timestamp; shareCardDesign joins it so
// a redesign also changes every URL.
func shareCardVersion(event *Event) string {
	h := fnv.New64a()
	scheduled := ""
	if event.ScheduledAt != nil {
		scheduled = event.ScheduledAt.UTC().Format(time.RFC3339)
	}
	upload := ""
	if event.CoverUploadID != nil {
		upload = *event.CoverUploadID
	}
	for _, part := range []string{
		shareCardDesign, event.Title, event.EventDate, event.Time, event.Location, event.CoverKey, upload, scheduled, event.GroupType,
		event.Gender, strconv.Itoa(event.MinAge), strconv.Itoa(event.MaxAge), event.AgeSelectionMode,
	} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return strconv.FormatUint(h.Sum64(), 36)
}
