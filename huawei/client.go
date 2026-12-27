package huawei

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// ErrAuth means Huawei rejected the stored credentials, so the user must sign in again.
var ErrAuth = errors.New("huawei: sign-in required")

// CloudError is a failed request that signing in again wouldn't fix.
type CloudError struct {
	Path    string
	Code    int64
	Message string
}

func (e *CloudError) Error() string {
	return fmt.Sprintf("huawei: %s: code %d: %s", e.Path, e.Code, e.Message)
}

// Tokens is a signed-in Huawei account. Its JSON matches the Python version's tokens.json.
type Tokens struct {
	Region           Region  `json:"region"`
	DataRegion       Region  `json:"data_region"`
	AccessToken      string  `json:"access_token"`
	RefreshToken     string  `json:"refresh_token"`
	UID              string  `json:"uid"`
	SiteID           any     `json:"site_id"`
	NationalCode     string  `json:"national_code"`
	SrvNationalCode  string  `json:"srv_national_code"`
	ExpiresAt        float64 `json:"expires_at"`
	RefreshExpiresAt float64 `json:"refresh_expires_at"`
}

// ParseTokens decodes tokens and checks that they can be used.
func ParseTokens(data []byte) (Tokens, error) {
	var tokens Tokens
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&tokens); err != nil {
		return tokens, fmt.Errorf("huawei: decode tokens: %w", err)
	}
	if _, ok := regions[tokens.Region]; !ok {
		return tokens, fmt.Errorf("huawei: unknown region %q", tokens.Region)
	}
	if tokens.RefreshToken == "" {
		return tokens, fmt.Errorf("%w: no refresh token", ErrAuth)
	}

	return tokens, nil
}

func (t *Tokens) dataRegion() Region {
	if site, ok := toInt(t.SiteID); ok {
		if region, known := siteRegions[site]; known {
			return region
		}
	}

	return t.Region
}

func (t *Tokens) dataHost() string { return regions[t.dataRegion()].data }

// Client reads one account's data. It is not safe for concurrent use.
type Client struct {
	tokens Tokens
	save   func(ctx context.Context, tokens Tokens) error
	http   *http.Client
	delay  time.Duration
}

// NewClient calls save whenever Huawei issues new tokens. The old ones may stop
// working, so a failed save fails the request.
func NewClient(tokens Tokens, save func(ctx context.Context, tokens Tokens) error, transport http.RoundTripper, delay time.Duration) *Client {
	return &Client{
		tokens: tokens,
		save:   save,
		delay:  delay,
		http: &http.Client{
			Transport:     transport,
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func epoch(seconds float64) time.Time { return time.UnixMilli(int64(seconds * 1000)) }

func (c *Client) refresh(ctx context.Context) error {
	if c.tokens.RefreshExpired(time.Now()) {
		return fmt.Errorf("%w: the refresh token is older than 180 days", ErrAuth)
	}

	body := Record{"refreshToken": c.tokens.RefreshToken, "appId": hmsAppID}
	send := func() (Record, error) {
		header := http.Header{}
		if c.tokens.UID != "" {
			header.Set("x-huid", c.tokens.UID)
		}

		return c.send(ctx, regions[c.tokens.Region].session, refreshPath, body, header)
	}
	answer, err := send()
	if err != nil {
		return err
	}
	if code, _ := resultCode(answer); code == codeBadHUID && c.tokens.UID != "" {
		c.tokens.UID = ""
		if answer, err = send(); err != nil {
			return err
		}
	}
	if err := check(refreshPath, answer); err != nil {
		return err
	}

	if err := c.tokens.apply(answer); err != nil {
		return err
	}

	return c.save(ctx, c.tokens)
}

// post queries the data cloud. It refreshes the access token when it is about to
// expire, and once more if Huawei rejects it anyway.
func (c *Client) post(ctx context.Context, path string, query Record) (Record, error) {
	if c.tokens.AccessToken == "" || time.Now().After(epoch(c.tokens.ExpiresAt).Add(-tokenSlack)) {
		if err := c.refresh(ctx); err != nil {
			return nil, err
		}
	}

	answer, err := c.sendData(ctx, path, query)
	if err != nil {
		return nil, err
	}
	code, _ := resultCode(answer)
	if slices.Contains(authFailedCodes, code) {
		if err := c.refresh(ctx); err != nil {
			return nil, err
		}
		if answer, err = c.sendData(ctx, path, query); err != nil {
			return nil, err
		}
		code, _ = resultCode(answer)
	}
	if code == codeBadHUID && c.tokens.UID != "" {
		c.tokens.UID = ""
		if err := c.save(ctx, c.tokens); err != nil {
			return nil, err
		}
		if answer, err = c.sendData(ctx, path, query); err != nil {
			return nil, err
		}
	}

	return answer, check(path, answer)
}

func (c *Client) sendData(ctx context.Context, path string, query Record) (Record, error) {
	body := Record{
		"token":     c.tokens.AccessToken,
		"tokenType": tokenType,
		"appId":     appID,
		"ts":        time.Now().UnixMilli(),
		"source":    1,
	}
	if c.tokens.SiteID != nil {
		body["siteId"] = c.tokens.SiteID
	}
	for key, value := range query {
		body[key] = value
	}

	header := http.Header{}
	header.Set("Authorization", "Bearer "+c.tokens.AccessToken)
	header.Set("x-token", c.tokens.AccessToken)
	header.Set("x-token-type", strconv.Itoa(tokenType))
	if c.tokens.UID != "" {
		header.Set("x-huid", c.tokens.UID)
	}

	return c.send(ctx, c.tokens.dataHost(), path, body, header)
}

func (c *Client) send(ctx context.Context, host, path string, body Record, header http.Header) (Record, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, host+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header = header
	header.Set("Content-Type", "application/json;charset=UTF-8")
	header.Set("Accept", "application/json")
	header.Set("User-Agent", userAgent)
	header.Set("x-version", appVersion)
	header.Set("x-ts", strconv.FormatInt(time.Now().UnixMilli(), 10))
	header.Set("x-request-id", rand.Text())

	response, err := c.http.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, &CloudError{Path: path, Message: err.Error()}
	}
	defer response.Body.Close()

	content, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, &CloudError{Path: path, Code: int64(response.StatusCode), Message: err.Error()}
	}
	value, err := decode(content)
	answer := object(value)
	if err != nil || answer == nil {
		return nil, &CloudError{path, int64(response.StatusCode), "the response is not a JSON object"}
	}
	if _, present := resultCode(answer); response.StatusCode >= 400 && !present {
		return nil, &CloudError{path, int64(response.StatusCode), resultMessage(answer)}
	}

	return answer, nil
}

func resultCode(answer Record) (int64, bool) {
	for _, key := range []string{"resultCode", "code", "retCode"} {
		if answer[key] != nil {
			code, ok := toInt(answer[key])
			if !ok {
				code = -1
			}

			return code, true
		}
	}

	return 0, false
}

func resultMessage(answer Record) string {
	if message := firstOf(answer, "resultDesc", "errorMsg", "message", "errorDesc", "retMsg"); message != nil {
		return Text(message)
	}

	return "no description"
}

func check(path string, answer Record) error {
	code, _ := resultCode(answer)
	switch {
	case code == 0:
		return nil
	case slices.Contains(fatalCodes, code):
		return fmt.Errorf("%w: %s: code %d: %s", ErrAuth, path, code, resultMessage(answer))
	}

	return &CloudError{path, code, resultMessage(answer)}
}

func (c *Client) pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(c.delay):
		return nil
	}
}

func dayNumber(day time.Time) int {
	return day.Year()*10_000 + int(day.Month())*100 + day.Day()
}

// eachWindow calls fetch for consecutive windows of at most days days, both ends inclusive.
func (c *Client) eachWindow(ctx context.Context, from, to time.Time, days int, fetch func(from, to int) error) error {
	for start := from; !start.After(to); start = start.AddDate(0, 0, days) {
		if start != from {
			if err := c.pause(ctx); err != nil {
				return err
			}
		}
		end := start.AddDate(0, 0, days-1)
		if end.After(to) {
			end = to
		}
		if err := fetch(dayNumber(start), dayNumber(end)); err != nil {
			return err
		}
	}

	return nil
}

func (c *Client) BindDevices(ctx context.Context) (Record, error) {
	return c.post(ctx, pathBindDevices, nil)
}

// SportsStat passes each month-sized answer of daily activity totals to each.
func (c *Client) SportsStat(ctx context.Context, from, to time.Time, each func(Record) error) error {
	return c.eachWindow(ctx, from, to, 30, func(start, end int) error {
		answer, err := c.post(ctx, pathSportsStat, Record{"startTime": start, "endTime": end, "dataSource": 2})
		if err != nil {
			return err
		}

		return each(answer)
	})
}

// HealthStat passes each month-sized answer of daily health summaries to each.
func (c *Client) HealthStat(ctx context.Context, from, to time.Time, each func(Record) error) error {
	return c.eachWindow(ctx, from, to, 30, func(start, end int) error {
		answer, err := c.post(ctx, pathHealthStat, Record{
			"startTime": start, "endTime": end, "types": healthStatTypes, "deviceCode": 0, "dataSource": 2,
		})
		if err != nil {
			return err
		}

		return each(answer)
	})
}

// SportsDetail returns the per-minute segments of detected sports.
func (c *Client) SportsDetail(ctx context.Context, from, to time.Time) ([]Record, error) {
	return c.byTime(ctx, pathSportsDetail, from, to, Record{"queryType": 1, "dataType": 2, "sportTypes": sessionSports})
}

// HealthData returns the smart-scale weigh-ins.
func (c *Client) HealthData(ctx context.Context, from, to time.Time) ([]Record, error) {
	return c.byTime(ctx, pathHealthData, from, to, Record{"type": typeWeight, "queryType": 1, "dataType": 2})
}

func (c *Client) byTime(ctx context.Context, path string, from, to time.Time, query Record) ([]Record, error) {
	var records []Record
	seen := map[string]bool{}
	err := c.eachWindow(ctx, from, to, windowDays, func(start, end int) error {
		query["startTime"], query["endTime"] = start, end
		answer, err := c.post(ctx, path, query)
		if err != nil {
			return err
		}
		for _, record := range rows(Record{"data": object(answer["data"])}) {
			key := fmt.Sprint(firstOf(record, "dataId"), record["recordId"], record["startTime"], record["type"])
			if !seen[key] {
				seen[key] = true
				records = append(records, record)
			}
		}

		return nil
	})

	return records, err
}

// SyncVersions returns the newest version of each series in the cloud.
func (c *Client) SyncVersions(ctx context.Context, ids []int64) (map[int64]int64, error) {
	ids = slices.Sorted(slices.Values(ids))
	versions := map[int64]int64{}
	for batch := range slices.Chunk(ids, syncVersionsBatch) {
		keys := make([]Record, len(batch))
		for i, id := range batch {
			keys[i] = Record{"type": id, "dataType": 2}
		}
		answer, err := c.post(ctx, pathSyncVersions, Record{"syncKeys": keys})
		if err != nil {
			return nil, err
		}
		for _, entry := range objects(answer["versions"]) {
			id, okID := toInt(entry["type"])
			version, okVersion := toInt(entry["version"])
			if okID && okVersion {
				versions[id] = version
			}
		}
		if err := c.pause(ctx); err != nil {
			return nil, err
		}
	}

	return versions, nil
}

// Series returns the records of a series that are newer than version, up to
// target, and the version to continue from next time.
func (c *Client) Series(ctx context.Context, series Series, version, target int64) ([]Record, int64, error) {
	path, query := pathHealthByVersion, Record{"type": series.ID, "dataType": 2, "deviceCode": 0}
	switch {
	case series.ID == SportSegments:
		path, query = pathSportsByVersion, Record{"dataType": 2, "deviceCode": 0}
	case series.Category == Sequences:
		path, query["subTypes"] = pathSequenceVersion, []int{}
	}

	return c.byVersion(ctx, path, query, version, target, 100)
}

// MotionPaths returns the recorded workouts newer than version, with their tracks.
func (c *Client) MotionPaths(ctx context.Context, version int64) ([]Record, int64, error) {
	return c.byVersion(ctx, pathMotionPathByVers, Record{"dataType": 1, "deviceCode": 0}, version, 0, 20)
}

// byVersion reads pages until it reaches target, or until the version stops
// advancing when target is 0.
func (c *Client) byVersion(ctx context.Context, path string, query Record, version, target int64, maxPages int) ([]Record, int64, error) {
	var records []Record
	for range maxPages {
		query["version"] = version
		answer, err := c.post(ctx, path, query)
		if err != nil {
			return nil, version, err
		}
		records = append(records, rows(answer)...)

		next, _ := toInt(answer["currentVersion"])
		if next <= version {
			break
		}
		version = next
		if target > 0 && version >= target {
			break
		}
		if err := c.pause(ctx); err != nil {
			return nil, version, err
		}
	}

	return records, version, nil
}
