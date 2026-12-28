// Package update knows which Wristbridge runs, and whether a newer release exists.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"
)

// Running is set at build time from git describe, such as v0.2.0 or
// v0.2.0-3-g1a2b3c4. A build that no release contains is "dev".
var Running string

// LatestRelease is where GitHub names the newest release.
const LatestRelease = "https://api.github.com/repos/bernoussama/wristbridge/releases/latest"

// Number is a release.
type Number struct {
	Major, Minor, Patch int
}

func (n Number) String() string { return fmt.Sprintf("v%d.%d.%d", n.Major, n.Minor, n.Patch) }

var described = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-\d+-g[0-9a-f]+)?(?:-dirty)?$`)

// Parse reads what git describe wrote. ok is false for a name that no release
// has: "dev", a bare commit, or a prerelease such as v0.3.0-rc1.
func Parse(name string) (Number, bool) {
	found := described.FindStringSubmatch(name)
	if found == nil {
		return Number{}, false
	}
	var numbers [3]int
	for i, text := range found[1:] {
		number, err := strconv.Atoi(text)
		if err != nil {
			return Number{}, false
		}
		numbers[i] = number
	}

	return Number{numbers[0], numbers[1], numbers[2]}, true
}

// Newer says whether n is a later release than other.
func (n Number) Newer(other Number) bool {
	for _, pair := range [][2]int{{n.Major, other.Major}, {n.Minor, other.Minor}, {n.Patch, other.Patch}} {
		if pair[0] != pair[1] {
			return pair[0] > pair[1]
		}
	}

	return false
}

// Name is what to call this build.
func Name() string {
	if Running == "" {
		return "dev"
	}

	return Running
}

// Release is the newest release that GitHub named.
type Release struct {
	Number Number
	URL    string // Where its notes are.
}

// Checker asks which release is newest, and remembers the answer.
type Checker struct {
	// On is false where the owner asked not to be told about updates.
	On bool
	// Transport reaches GitHub. A test stands in for it.
	Transport http.RoundTripper
	// URL answers with the newest release. Empty means GitHub's.
	URL    string
	latest atomic.Pointer[Release]
}

// Check asks once. A failed ask keeps the last answer, so a server that is
// offline still knows what it heard before.
func (c *Checker) Check(ctx context.Context) error {
	// The owner's no holds, whoever asks.
	if !c.On {
		return nil
	}
	address, transport := c.URL, c.Transport
	if address == "" {
		address = LatestRelease
	}
	if transport == nil {
		transport = http.DefaultTransport
	}
	client := &http.Client{
		Transport: transport, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	// The name says which build asks, and nothing else does.
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "wristbridge/"+Name())
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the release list answered %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return err
	}
	var found struct {
		Tag string `json:"tag_name"`
		URL string `json:"html_url"`
	}
	if err := json.Unmarshal(body, &found); err != nil {
		return err
	}
	number, ok := Parse(found.Tag)
	if !ok || found.URL == "" {
		return fmt.Errorf("the newest release is called %q", found.Tag)
	}
	c.latest.Store(&Release{Number: number, URL: found.URL})

	return nil
}

// Available is the newest release, when it is newer than this build. A build
// that no release contains can't tell.
func (c *Checker) Available() (Release, bool) {
	release := c.latest.Load()
	running, ok := Parse(Name())
	if release == nil || !ok || !release.Number.Newer(running) {
		return Release{}, false
	}

	return *release, true
}
