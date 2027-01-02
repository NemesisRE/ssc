package i18n

import (
	"testing"
	"time"
)

func TestDates(t *testing.T) {
	t.Cleanup(func() { SetLanguage("en"); UseFormats("", "") })
	at := time.Date(2026, 3, 9, 0, 5, 7, 0, time.Local)
	for _, c := range []struct{ lang, date, clock, want, exact string }{
		{"en", "", "", "2026-03-09 00:05", "2026-03-09 00:05:07"},
		{"de", "", "", "09.03.2026 00:05", "09.03.2026 00:05:07"},
		{"de", "%m/%d/%y", "%I:%M %p", "03/09/26 12:05 AM", "03/09/26 12:05:07 AM"},
		{"en", "%e. %m. %Y", "%Hh%M:%S", " 9. 03. 2026 00h05:07", " 9. 03. 2026 00h05:07"},
		{"en", "%d Jan 2006 %%", "%H", "09 Jan 2006 % 00", "09 Jan 2006 % 00:05:07"},
	} {
		SetLanguage(c.lang)
		UseFormats(c.date, c.clock)
		if got := DateTime(at); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
		if got := Exact(at.UTC()); got != c.exact {
			t.Errorf("%+v: %q", c, got)
		}
	}
	for _, lang := range Languages() { // a translation has to be a layout of Go
		SetLanguage(lang)
		UseFormats("", "")
		if back, err := time.ParseInLocation(T("2006-01-02"), Date(at), time.Local); err != nil || back.YearDay() != at.YearDay() || back.Year() != at.Year() {
			t.Errorf("%s: %q, %v", lang, Date(at), err)
		}
	}
}

func TestCheckFormat(t *testing.T) {
	for format, ok := range map[string]bool{
		"%d.%m.%Y": true, "%Y%%": true, "%d.%m.%Y %H:%M": false, "DD.MM.YYYY": false, "%": false, "%d%": false, "%%": false, "%d\n%m": false, "%ä": false,
	} {
		if err := CheckFormat(format, DateParts); (err == nil) != ok {
			t.Errorf("%q: %v", format, err)
		}
	}
}
