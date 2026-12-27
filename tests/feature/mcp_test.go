package feature

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/database/factories"
	"app/sandbox"
	"app/tests"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == sandbox.Argument {
		if err := sandbox.Child(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}

		return
	}
	os.Exit(m.Run())
}

type reply struct {
	Result struct {
		Tools   []struct{ Name string }
		Content []struct{ Text string }
		IsError bool
	}
}

func rpc(t *testing.T, client *laraveltest.Client, method string, params any) reply {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	response := client.Do(request)
	response.AssertOK()
	var out reply
	if err := json.Unmarshal([]byte(response.Body), &out); err != nil {
		t.Fatalf("%v in %s", err, response.Body)
	}

	return out
}

func withToken(t *testing.T, client *laraveltest.Client, scopes ...string) *laraveltest.Client {
	t.Helper()
	user := client.Create(factories.User)
	token, err := auth.CreateToken(client.Context(), &user, "test", auth.WithScopes(scopes...))
	if err != nil {
		t.Fatal(err)
	}

	return client.WithToken(token.PlainText())
}

func TestMCPNeedsATokenWithTheReadScope(t *testing.T) {
	client := tests.New(t)

	client.PostJSON("/mcp", map[string]any{}).AssertUnauthorized().AssertHeaderContains("WWW-Authenticate", `Bearer scope="health:read"`)
	withToken(t, client, "health:sync").PostJSON("/mcp", map[string]any{}).AssertForbidden()
}

func TestMCPOffersSyncOnlyWithItsScope(t *testing.T) {
	client := tests.New(t)

	for _, test := range []struct{ scopes, tools []string }{
		{[]string{"health:read"}, []string{"run_script", "search_docs"}},
		{[]string{"health:read", "health:sync"}, []string{"run_script", "search_docs", "sync"}},
	} {
		var names []string
		for _, tool := range rpc(t, withToken(t, client, test.scopes...), "tools/list", map[string]any{}).Result.Tools {
			names = append(names, tool.Name)
		}
		if !slices.Equal(names, test.tools) {
			t.Errorf("%v offers %v, want %v", test.scopes, names, test.tools)
		}
	}
}

func TestMCPRunsScriptsOnSyncedData(t *testing.T) {
	client := tests.New(t)
	_, err := db.Exec(client.Context(), `insert into daily_health (date, sleep_deep_min, sleep_hrv_ms, raw_json, updated_at)
		values ('2026-12-24', 102, 39.5, '{}', ''), ('2026-12-25', null, null, '{}', '')`)
	if err != nil {
		t.Fatal(err)
	}
	agent := withToken(t, client, "health:read")

	for _, test := range []struct {
		code, want string
		fails      bool
	}{
		{`async () => (await huawei.healthStat({ from: '2026-12-24', to: '2026-12-25' })).map(d => [d.date, d.sleep.deepMin ?? null, d.sleep.hrvMs ?? null])`,
			`[["2026-12-24",102,39.5],["2026-12-25",null,null]]`, false},
		{`async () => huawei.motionPath()`, `[]`, false},
		{`async () => huawei.healthStat({ day: 3 })`, `unknown field "day"`, true},
		{`async () => huawei.healthDataByVersion({ type: 'PULSE' })`, `use one of BASIC_SLEEP`, true},
		{`async () => huawei.sleep()`, `there is no huawei.sleep; use one of healthStat`, true},
		{"```js\nasync () => 1;\n```", `1`, false},
		{`return 1`, `code must be one async arrow function`, true},
	} {
		result := rpc(t, agent, "tools/call", map[string]any{"name": "run_script", "arguments": map[string]any{"code": test.code}}).Result
		if result.IsError != test.fails || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, test.want) {
			t.Errorf("%s returned %+v, want %s", test.code, result, test.want)
		}
	}
}

func TestMCPLimitsGuessesPerVisitor(t *testing.T) {
	client := tests.New(t)
	guess := func(visitor string) int {
		request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		request.RemoteAddr = "172.18.0.2:1234" // A proxy in the next container.
		request.Header.Set("Authorization", "Bearer hh_guess")
		request.Header.Set("X-Forwarded-For", visitor)

		return client.Do(request).Status
	}
	last := 0
	for range 125 {
		last = guess("203.0.113.1")
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("guess 125 got %d; want 429", last)
	}
	if other := guess("203.0.113.2"); other != http.StatusUnauthorized {
		t.Errorf("another visitor got %d; want 401", other)
	}
}

func TestMCPSaysWhenThereCanBeNoData(t *testing.T) {
	agent := withToken(t, tests.New(t), "health:read")

	result := rpc(t, agent, "tools/call", map[string]any{"name": "run_script", "arguments": map[string]any{"code": `async () => huawei.healthStat()`}}).Result
	if !result.IsError || !strings.Contains(result.Content[0].Text, "huawei:login") {
		t.Errorf("run_script returned %+v", result)
	}
	docs := rpc(t, agent, "tools/call", map[string]any{"name": "search_docs", "arguments": map[string]any{"query": ""}}).Result
	if !strings.Contains(docs.Content[0].Text, "No Huawei account is linked") {
		t.Errorf("search_docs returned %+v", docs)
	}
}
