package update

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseReadsWhatGitDescribeWrites(t *testing.T) {
	for name, test := range map[string]struct {
		written string
		want    Number
		ok      bool
	}{
		"a release":     {"v0.2.0", Number{0, 2, 0}, true},
		"after it":      {"v0.2.0-3-g1a2b3c4", Number{0, 2, 0}, true},
		"dirty":         {"1.2.3-dirty", Number{1, 2, 3}, true},
		"without the v": {"0.10.1", Number{0, 10, 1}, true},
		"a bare commit": {"1a2b3c4", Number{}, false},
		"dev":           {"dev", Number{}, false},
		"nothing":       {"", Number{}, false},
		"two parts":     {"v0.2", Number{}, false},
		"a prerelease":  {"v0.3.0-rc1", Number{}, false},
		"too large":     {"v99999999999999999999.0.0", Number{}, false},
	} {
		n, ok := Parse(test.written)
		if ok != test.ok || n != test.want {
			t.Errorf("%s: %q parsed as %v, %v", name, test.written, n, ok)
		}
	}
}

func TestNewerComparesNumbersNotText(t *testing.T) {
	for name, test := range map[string]struct {
		n, other string
		newer    bool
	}{
		"patch":               {"v0.2.1", "v0.2.0", true},
		"minor":               {"v0.10.0", "v0.9.9", true},
		"major":               {"v1.0.0", "v0.99.99", true},
		"the same":            {"v0.2.0", "v0.2.0", false},
		"older":               {"v0.1.9", "v0.2.0", false},
		"built after it":      {"v0.2.0-3-g1a2b3c4", "v0.2.0", false},
		"released after it":   {"v0.2.0", "v0.2.0-3-g1a2b3c4", false},
		"ten after nine nine": {"v0.9.10", "v0.10.0", false},
	} {
		n, _ := Parse(test.n)
		other, _ := Parse(test.other)
		if got := n.Newer(other); got != test.newer {
			t.Errorf("%s: %q newer than %q: got %v", name, test.n, test.other, got)
		}
	}
}

// github stands in for GitHub. It answers with status and reply. A redirect
// leads to a page that would satisfy the checker, if it followed one.
type github struct {
	status int
	reply  string
	agent  string
}

func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/elsewhere" {
		_, _ = io.WriteString(w, `{"tag_name":"v9.9.9","html_url":"https://example.test/elsewhere"}`)
		return
	}
	g.agent = r.Header.Get("User-Agent")
	if g.status == http.StatusFound {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
		return
	}
	w.WriteHeader(g.status)
	_, _ = io.WriteString(w, g.reply)
}

func TestCheckAsksOnceAndKeepsTheLastGoodAnswer(t *testing.T) {
	github := &github{}
	server := httptest.NewServer(github)
	defer server.Close()
	checker := &Checker{On: true, Transport: server.Client().Transport, URL: server.URL}
	const notes = `{"tag_name":"v0.2.0","html_url":"https://example.test/v0.2.0"}`
	Running = "v0.1.0"
	t.Cleanup(func() { Running = "" })

	if _, ok := checker.Available(); ok {
		t.Fatal("something is available before anyone asked")
	}
	github.status, github.reply = http.StatusOK, notes
	if err := checker.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if github.agent != "wristbridge/v0.1.0" {
		t.Errorf("asked as %q", github.agent)
	}
	release, ok := checker.Available()
	if !ok || release.Number.String() != "v0.2.0" || release.URL != "https://example.test/v0.2.0" {
		t.Fatalf("available: %+v, %v", release, ok)
	}

	// An answer that can't be used changes nothing.
	for name, answer := range map[string]struct {
		status int
		reply  string
	}{
		"unreachable":    {http.StatusServiceUnavailable, ""},
		"not JSON":       {http.StatusOK, "late"},
		"no number":      {http.StatusOK, `{"tag_name":"nightly","html_url":"https://example.test/n"}`},
		"no notes":       {http.StatusOK, `{"tag_name":"v0.3.0"}`},
		"sent elsewhere": {http.StatusFound, ""},
	} {
		github.status, github.reply = answer.status, answer.reply
		if err := checker.Check(t.Context()); err == nil {
			t.Errorf("%s: the answer was taken", name)
		}
		if release, ok := checker.Available(); !ok || release.Number.String() != "v0.2.0" {
			t.Errorf("%s: now %+v, %v is available", name, release, ok)
		}
	}

	// A build that is the release, or newer, is up to date.
	github.status, github.reply = http.StatusOK, notes
	for _, running := range []string{"v0.2.0", "v0.2.0-5-g1a2b3c4", "v0.3.0"} {
		Running = running
		if err := checker.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, ok := checker.Available(); ok {
			t.Errorf("%s was told to update to v0.2.0", running)
		}
	}

	// The owner's no holds, whoever asks.
	off := &Checker{}
	if err := off.Check(t.Context()); err != nil || off.latest.Load() != nil {
		t.Errorf("an off checker asked: %v, %v", err, off.latest.Load())
	}

	// A build that no release contains can't compare, so it says nothing.
	Running = ""
	github.reply = `{"tag_name":"v0.3.0","html_url":"https://example.test/v0.3.0"}`
	if err := checker.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := checker.Available(); ok {
		t.Error("a dev build was told to update")
	}
	if Name() != "dev" {
		t.Errorf("a build without a name is called %q", Name())
	}
}
