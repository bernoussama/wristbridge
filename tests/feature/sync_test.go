package feature

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/health"
	"app/huawei"
	"app/services"
	"app/tests"
)

// history is a cloud with one old workout and one old weigh-in. It counts the
// requests that reach back further than the normal sync does. With a step, each
// page of workouts moves the version on by only that much.
type history struct {
	step                         time.Duration
	now                          time.Time
	failPaths, failWeights       bool
	pathRequests, weightRequests int
}

func (h *history) RoundTrip(r *http.Request) (*http.Response, error) {
	var query struct{ Version, StartTime int64 }
	if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
		return nil, err
	}
	old := h.now.AddDate(0, -4, 0)
	body := huawei.Record{"resultCode": 0}
	switch path.Base(r.URL.Path) {
	case "getMotionPathByVersion":
		// The normal sync goes on from this version.
		body["currentVersion"] = h.now.UnixMilli()
		if next := query.Version + h.step.Milliseconds(); h.step > 0 && next < h.now.UnixMilli() {
			h.pathRequests++
			body["currentVersion"] = next

			break
		}
		if query.Version >= old.UnixMilli() {
			break
		}
		h.pathRequests++
		body["currentVersion"] = old.UnixMilli()
		body["detailInfos"] = []huawei.Record{{
			"recordId": "old-run", "sportType": 258, "startTime": old.UnixMilli(), "endTime": old.Add(time.Hour).UnixMilli(), "totalDistance": 8000,
		}}
		if h.failPaths {
			body = huawei.Record{"resultCode": 1001}
		}
	case "getHealthData":
		day, err := time.Parse("20060102", json.Number(huawei.Text(query.StartTime)).String())
		if err != nil {
			return nil, err
		}
		if h.now.Sub(day) < 60*24*time.Hour {
			break
		}
		h.weightRequests++
		if from := old.Sub(day); from >= 0 && from < 7*24*time.Hour {
			body["data"] = huawei.Record{"weights": []huawei.Record{{"dataId": 1, "startTime": old.UnixMilli(), "samplePoints": []huawei.Record{{
				"key": "WEIGHT_BODYFAT_BROAD", "startTime": old.UnixMilli(), "value": `{"bodyWeight": 71.4, "height": 180}`,
			}}}}}
			if h.failWeights {
				body = huawei.Record{"resultCode": 1001}
			}
		}
	}

	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(huawei.JSON(body)))}, nil
}

func runSync(t *testing.T, client *laraveltest.Client) health.Run {
	t.Helper()
	run, err := services.From(client.Context()).Health.Sync(client.Context(), health.SyncOptions{})
	if err != nil {
		t.Fatal(err)
	}

	return run
}

func count(t *testing.T, client *laraveltest.Client, table string) int {
	t.Helper()
	rows, err := db.SelectOne[int](client.Context(), "select count(*) from "+table)
	if err != nil {
		t.Fatal(err)
	}

	return rows
}

// summaries is a cloud with an old day, and a recent day whose old answer is
// emptier than what is stored. It fails the daily health while fail is set.
type summaries struct {
	history
	fail     bool
	old      int
	requests int
}

func (s *summaries) RoundTrip(r *http.Request) (*http.Response, error) {
	var query struct{ StartTime int }
	name := path.Base(r.URL.Path)
	if name != "getSportsStat" && name != "getHealthStat" {
		return s.history.RoundTrip(r)
	}
	if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
		return nil, err
	}
	body := huawei.Record{"resultCode": 0}
	// Only the fetch of the past year starts this early.
	if date := func(months int) int {
		day, _ := strconv.Atoi(s.now.AddDate(0, months, 0).Format("20060102"))

		return day
	}; query.StartTime < date(-3) {
		s.requests++
		recent := date(0)
		switch {
		case name == "getSportsStat":
			body["sportStat"] = []huawei.Record{
				{"recordDay": s.old, "sportBasicInfo": huawei.Record{"steps": 4000}},
				{"recordDay": recent, "sportBasicInfo": huawei.Record{}},
			}
		case s.fail:
			body = huawei.Record{"resultCode": 1001}
		default:
			body["heartRateTotal"] = []huawei.Record{
				{"recordDay": s.old, "heartRateBasic": huawei.Record{"lastRestHeartRate": 55}},
				{"recordDay": recent, "heartRateBasic": huawei.Record{"lastRestHeartRate": 99}},
			}
		}
	}

	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(huawei.JSON(body)))}, nil
}

func TestTheDaysOfTheYearBeforeAreAddedOnceWithoutReplacingAny(t *testing.T) {
	now := time.Now().UTC()
	old := now.AddDate(0, -6, 0)
	cloud := &summaries{history: history{now: now}, fail: true}
	cloud.old, _ = strconv.Atoi(old.Format("20060102"))
	client := syncedBefore(t, &cloud.history)
	services.From(client.Context()).Health.Transport = cloud
	today := now.Format(time.DateOnly)
	exec(t, client, `insert into daily_activity (date, steps, raw_json, updated_at) values ('`+today+`', 900, '{}', '')`)
	exec(t, client, `insert into daily_health (date, hr_resting, raw_json, updated_at) values ('`+today+`', 58, '{}', '')`)

	if run := runSync(t, client); run.Status != "partial" {
		t.Errorf("a failed history gave %+v", run)
	}
	cloud.fail = false
	if run := runSync(t, client); run.Status != "ok" {
		t.Errorf("the retry gave %+v", run)
	}
	requests := cloud.requests
	runSync(t, client)
	if requests == 0 || cloud.requests != requests {
		t.Errorf("%d requests, then %d", requests, cloud.requests)
	}

	value := func(query string) float64 {
		t.Helper()
		got, err := db.SelectOne[float64](client.Context(), query)
		if err != nil {
			t.Fatal(err)
		}

		return got
	}
	day := old.Format(time.DateOnly)
	equal(t, "old steps", value("select steps from daily_activity where date = '"+day+"'"), 4000.0)
	equal(t, "old resting", value("select hr_resting from daily_health where date = '"+day+"'"), 55.0)
	equal(t, "today's steps", value("select steps from daily_activity where date = '"+today+"'"), 900.0)
	equal(t, "today's resting", value("select hr_resting from daily_health where date = '"+today+"'"), 58.0)
}

// syncedBefore is like production: already synced, with a cursor past the old workout.
func syncedBefore(t *testing.T, cloud *history) *laraveltest.Client {
	t.Helper()
	client := tests.New(t)
	now := cloud.now
	service := &services.From(client.Context()).Health
	service.Transport, service.RequestDelay = cloud, 0
	if err := health.SaveTokens(client.Context(), huawei.Tokens{
		Region: "dre", AccessToken: "a", RefreshToken: "r",
		ExpiresAt: float64(now.Add(time.Hour).Unix()), RefreshExpiresAt: float64(now.Add(24 * time.Hour).Unix()),
	}); err != nil {
		t.Fatal(err)
	}
	at := now.Add(-time.Hour).Format(time.RFC3339)
	exec(t, client, `insert into sync_runs (started_at, finished_at, status, days, full_sync) values ('`+at+`', '`+at+`', 'ok', 30, 1)`)
	exec(t, client, `insert into sync_cursors (cursor_key, last_version, updated_at) values ('motion_path', `+huawei.Text(now.Add(-time.Hour).UnixMilli())+`, '')`)

	return client
}

func TestTheYearBeforeIsFetchedOnceAndRetriedAfterAFailure(t *testing.T) {
	cloud := &history{now: time.Now().UTC(), failPaths: true, failWeights: true}
	client := syncedBefore(t, cloud)

	if run := runSync(t, client); run.Status != "partial" || run.Days != 3 {
		t.Errorf("a failed history gave %+v", run)
	}
	cloud.failPaths = false
	runSync(t, client)
	if workouts, weights := count(t, client, "workouts"), count(t, client, "body_measurements"); workouts != 1 || weights != 0 {
		t.Errorf("got %d workouts and %d weigh-ins, want only the workout", workouts, weights)
	}

	cloud.failWeights = false
	paths := cloud.pathRequests
	if run := runSync(t, client); run.Status != "ok" || count(t, client, "body_measurements") != 1 {
		t.Errorf("the retry gave %+v", run)
	}
	weights := cloud.weightRequests
	if run := runSync(t, client); len(run.Domains) != 6 {
		t.Errorf("still fetching the history: %+v", run.Domains)
	}
	if cloud.pathRequests != paths || cloud.weightRequests != weights || weights > 3*53 {
		t.Errorf("fetched again: %d then %d workout requests, %d then %d weight requests", paths, cloud.pathRequests, weights, cloud.weightRequests)
	}
}

func TestALongHistoryGoesOnWhereTheLastSyncStopped(t *testing.T) {
	cloud := &history{now: time.Now().UTC(), step: 12 * 24 * time.Hour}
	client := syncedBefore(t, cloud)

	runSync(t, client)
	if cloud.pathRequests != 20 {
		t.Errorf("the first sync asked for %d pages, want 20", cloud.pathRequests)
	}
	runSync(t, client)
	if run := runSync(t, client); len(run.Domains) != 6 || cloud.pathRequests > 31 {
		t.Errorf("%d pages, then %+v", cloud.pathRequests, run.Domains)
	}
}

func TestTheRunningServerSyncsOnlyWhenNoRunIsRecent(t *testing.T) {
	cloud := &history{now: time.Now()}
	client := syncedBefore(t, cloud)
	runs := count(t, client, "sync_runs")

	for range 2 {
		if err := client.Tick("huawei-sync"); err != nil {
			t.Fatal(err)
		}
	}

	if added := count(t, client, "sync_runs") - runs; added > 1 {
		t.Errorf("two ticks started %d syncs; want at most one", added)
	}
}

func exec(t *testing.T, client *laraveltest.Client, statement string) {
	t.Helper()
	if _, err := db.Exec(client.Context(), statement); err != nil {
		t.Fatal(err)
	}
}

func equal(t *testing.T, name string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %+v, want %+v", name, got, want)
	}
}

// quit cancels the sync at its first request, as stopping the server does.
type quit struct{ cancel context.CancelFunc }

func (q quit) RoundTrip(*http.Request) (*http.Response, error) {
	q.cancel()

	return nil, context.Canceled
}

func TestAnInterruptedSyncRunsAgain(t *testing.T) {
	client := syncedBefore(t, &history{now: time.Now()})
	exec(t, client, "delete from sync_runs")
	service := &services.From(client.Context()).Health
	ctx, cancel := context.WithCancel(client.Context())
	cloud := service.Transport
	service.Transport = quit{cancel}
	_ = service.SyncIfDue(ctx, time.Hour)
	service.Transport = cloud

	if err := client.Tick("huawei-sync"); err != nil {
		t.Fatal(err)
	}

	if runs := count(t, client, "sync_runs where status = 'ok'"); runs != 1 {
		t.Errorf("%d syncs finished after the interrupted one; want 1", runs)
	}
}

func TestAQuestionSyncsOldDataFirst(t *testing.T) {
	client := syncedBefore(t, &history{now: time.Now()}) // Last synced an hour ago.
	service := &services.From(client.Context()).Health
	agent := withToken(t, client, "health:read")
	asked := func(after time.Duration) int {
		service.SyncAfter = after
		before := count(t, client, "sync_runs")
		rpc(t, agent, "tools/call", map[string]any{"name": "run_script", "arguments": map[string]any{"code": "async () => 1"}})

		return count(t, client, "sync_runs") - before
	}

	equal(t, "syncs when an hour is fresh enough", asked(2*time.Hour), 0)
	equal(t, "syncs when an hour is old", asked(5*time.Minute), 1)
	equal(t, "syncs right after one", asked(5*time.Minute), 0)
}

// reach records the first day that each summary was asked for, as days ago, and
// fails the endpoint named by broken.
type reach struct {
	client *laraveltest.Client
	broken string
	days   map[string]int
}

func (c *reach) RoundTrip(r *http.Request) (*http.Response, error) {
	var query struct{ StartTime int }
	if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
		return nil, err
	}
	name, body := path.Base(r.URL.Path), huawei.Record{"resultCode": 0}
	if name == c.broken {
		body = huawei.Record{"resultCode": 1001}
	}
	if day, err := time.Parse("20060102", strconv.Itoa(query.StartTime)); err == nil {
		c.days[name] = max(c.days[name], int(c.client.Now().UTC().Sub(day).Hours()/24))
	}

	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(huawei.JSON(body)))}, nil
}

// syncedDaily is an account whose history is done and that has just synced. The
// returned function syncs and gives how many days ago each summary started.
func syncedDaily(t *testing.T) (*reach, func(health.SyncOptions) map[string]int) {
	t.Helper()
	client := syncedBefore(t, &history{now: time.Now().UTC()})
	client.TravelTo(time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour))
	for _, done := range []string{"past_workouts", "past_weigh_ins", "past_days"} {
		exec(t, client, `insert into sync_cursors (cursor_key, last_version, updated_at) values ('`+done+`', 1, '')`)
	}
	cloud := &reach{client: client}
	service := &services.From(client.Context()).Health
	service.Transport = cloud
	sync := func(options health.SyncOptions) map[string]int {
		t.Helper()
		cloud.days = map[string]int{}
		if _, err := service.Sync(client.Context(), options); err != nil {
			t.Fatal(err)
		}

		return cloud.days
	}
	sync(health.SyncOptions{})

	return cloud, sync
}

var summaryKinds = []string{"getSportsStat", "getHealthStat", "getHealthData", "getSportsDataByTime"}

func TestAFailedKindCatchesUpWithoutWideningTheOthers(t *testing.T) {
	for _, broken := range summaryKinds {
		t.Run(broken, func(t *testing.T) {
			cloud, sync := syncedDaily(t)
			cloud.broken = broken
			for range 40 {
				cloud.client.Travel(24 * time.Hour)
				sync(health.SyncOptions{})
			}
			cloud.broken = ""

			want := map[string]int{}
			for _, kind := range summaryKinds {
				want[kind] = 2
			}
			want[broken] = 42
			equal(t, "days back once it works", sync(health.SyncOptions{}), want)
			want[broken] = 2
			equal(t, "days back after that", sync(health.SyncOptions{}), want)
		})
	}
}

func TestAShortManualSyncDoesNotHideOlderDays(t *testing.T) {
	cloud, sync := syncedDaily(t)
	cloud.client.Travel(10 * 24 * time.Hour)
	everywhere := func(days int) map[string]int {
		want := map[string]int{}
		for _, kind := range summaryKinds {
			want[kind] = days
		}

		return want
	}

	equal(t, "manual", sync(health.SyncOptions{Days: 1}), everywhere(0))
	equal(t, "automatic", sync(health.SyncOptions{}), everywhere(12))
	cloud.client.Travel(10 * 24 * time.Hour)
	equal(t, "long manual", sync(health.SyncOptions{Days: 20}), everywhere(19))
	equal(t, "automatic after it", sync(health.SyncOptions{}), everywhere(2))
}

func TestAKindThatNeverWorkedKeepsItsFirstDay(t *testing.T) {
	cloud, sync := syncedDaily(t)
	exec(t, cloud.client, "delete from sync_runs")
	exec(t, cloud.client, "delete from sync_cursors where cursor_key not like 'past_%'")
	cloud.broken = "getSportsDataByTime"
	equal(t, "first sync", sync(health.SyncOptions{})[cloud.broken], 29)
	cloud.client.Travel(40 * 24 * time.Hour)
	sync(health.SyncOptions{})
	equal(t, "40 days later", sync(health.SyncOptions{})[cloud.broken], 69)
}
