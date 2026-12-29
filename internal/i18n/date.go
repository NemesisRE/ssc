package i18n

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// What a format of the user can contain, as in strftime. Names of months and days are
// missing, because they would only be there in English.
var (
	DateParts = []string{"%d", "%e", "%m", "%y", "%Y"}
	TimeParts = []string{"%H", "%I", "%M", "%S", "%p"}
)

// formats are those of the user. Empty ones follow the language.
var formats struct{ date, time string }

// UseFormats sets the formats of the user for dates and times, such as "%d.%m.%Y" and "%H:%M".
func UseFormats(date, clock string) { formats.date, formats.time = date, clock }

// CheckFormat returns what is wrong with a format that may only have some parts, or nil.
func CheckFormat(format string, parts []string) error {
	found := false
	rest := format
	for {
		_, after, ok := strings.Cut(rest, "%")
		if !ok {
			break
		}
		part := "%"
		if r := []rune(after); len(r) > 0 {
			part += string(r[0])
		}
		if part != "%%" && !slices.Contains(parts, part) {
			return errors.New(Tf("%q is not possible there, only %s", part, strings.Join(parts, " ")))
		}
		found = found || part != "%%"
		rest = after[len(part)-1:]
	}
	if !found || strings.ContainsFunc(format, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return errors.New(Tf("%q is no format, it needs some of %s", format, strings.Join(parts, " ")))
	}
	return nil
}

// Date writes the day of a time in the local time zone.
func Date(t time.Time) string {
	if formats.date != "" {
		return write(t, formats.date)
	}
	return t.Local().Format(T("2006-01-02"))
}

// Clock writes the time of the day without seconds.
func Clock(t time.Time) string {
	if formats.time != "" {
		return write(t, formats.time)
	}
	return t.Local().Format("15:04")
}

// DateTime writes a time in the local time zone without seconds.
func DateTime(t time.Time) string { return Date(t) + " " + Clock(t) }

// Exact is DateTime with seconds, for times that can be close together.
func Exact(t time.Time) string {
	clock := t.Local().Format("15:04:05")
	switch f := formats.time; {
	case f == "":
	case strings.Contains(f, "%S"):
		clock = write(t, f)
	case strings.Contains(f, "%M"):
		clock = write(t, strings.Replace(f, "%M", "%M:%S", 1))
	}
	return Date(t) + " " + clock
}

func write(t time.Time, format string) string {
	t = t.Local()
	return strings.NewReplacer(
		"%%", "%",
		"%d", t.Format("02"), "%e", t.Format("_2"), "%m", t.Format("01"), "%y", t.Format("06"), "%Y", t.Format("2006"),
		"%H", t.Format("15"), "%I", t.Format("03"), "%M", t.Format("04"), "%S", t.Format("05"), "%p", t.Format("PM"),
	).Replace(format)
}
