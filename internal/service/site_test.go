package service

import "testing"

func TestSitePath(t *testing.T) {
	for arg, want := range map[string]string{
		"":                                       "",
		"news/region":                            "news/region",
		"/news/region/":                          "news/region",
		"https://www.jw.org/en/":                 "",
		"https://www.jw.org/en/news/region/":     "news/region",
		"https://www.jw.org/de/n%C3%BCtzliches/": "nützliches",
		"https://www.jw.org/EN/News/":            "News",
	} {
		locale := "en"
		if arg == "https://www.jw.org/de/n%C3%BCtzliches/" {
			locale = "de"
		}
		if got := SitePath(arg, locale); got != want {
			t.Errorf("SitePath(%q, %q) = %q, want %q", arg, locale, got, want)
		}
	}
}
