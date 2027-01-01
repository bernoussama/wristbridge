// Package mcpserver lets agents answer health questions by writing small scripts
// against the synced data, so only the answer enters their context.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/auth"
	"go.laravel.com/date"

	"app/health"
	"app/oauth"
	"app/sandbox"
	"app/services"
)

const (
	ScopeRead = oauth.ScopeRead
	ScopeSync = oauth.ScopeSync
)

// syncWait is how long a script waits for new data before it runs on what is saved.
const syncWait = 20 * time.Second

const instructions = `The user's Huawei Health data: sleep, heart rate, HRV, stress, SpO2, steps, workouts, and weight.
Call search_docs to find the function and fields you need, then run_script to compute the answer. Do the filtering and math in the script and return only what you need.
An empty result can mean the dates are outside what was synced, so check the dates in search_docs before telling the user there is no data.`

type searchInput struct {
	Query string `json:"query" jsonschema:"what you're looking for, such as 'deep sleep' or 'heart rate during a run'; empty lists everything"`
}

type scriptInput struct {
	Code string `json:"code" jsonschema:"a plain JavaScript async arrow function that returns JSON-serializable data"`
}

type syncInput struct {
	Days int `json:"days,omitempty" jsonschema:"days of summaries to fetch again, 1 to 90; omit to fetch what is new"`
}

// Handler serves MCP over stateless streamable HTTP. It builds a server per
// request, since the tools a client sees depend on its token's scopes.
func Handler() http.Handler {
	return mcp.NewStreamableHTTPHandler(newServer, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// The check rejects a public Host on a loopback connection, which is what a
		// tunnel sends. It guards servers without authentication; this one needs a token.
		DisableLocalhostProtection: true,
	})
}

func newServer(r *http.Request) *mcp.Server {
	ctx := r.Context()
	data := services.From(ctx).Health
	server := mcp.NewServer(&mcp.Implementation{Name: "wristbridge", Title: "Wristbridge", Version: "1.0.0"},
		&mcp.ServerOptions{Instructions: instructions, Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}})
	closed := new(false)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_docs",
		Title:       "Search the health data functions",
		Description: "Find the huawei.* functions for run_script: signatures, returned fields, units, dates with data, and an example. Call this before writing a script.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: closed},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, any, error) {
		coverage, err := data.Coverage(ctx, health.Query{})
		if err != nil {
			return nil, nil, err
		}
		status, err := data.Status(ctx)
		if err != nil {
			return nil, nil, err
		}

		return text(docs(in.Query, status, coverage, date.Now(ctx).In(data.Zone))), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  "run_script",
		Title: "Run a script on the health data",
		Description: `Run a read-only JavaScript async arrow function over the user's health data and get back what it returns.
Example: async () => (await huawei.healthStat({ days: 14 })).map(d => ({ date: d.date, deep: d.sleep.deepMin, hrv: d.sleep.hrvMs }))
Functions: healthStat (daily sleep, heart rate, HRV, stress, SpO2), sportsStat (daily steps and activity), motionPath (recorded workouts), sportsDetail (detected workouts), healthData (weight), healthDataByVersion (raw samples), sampleSequenceByVersion, sportsDataByVersion, syncVersions, bindDevices. See search_docs for their options and fields.
Plain JavaScript without types, imports, network, or console. Limits: 2 seconds, 64 MB, 1,000 huawei calls, 40,000 characters of output. Aggregate in the script instead of returning raw samples.`,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: closed},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in scriptInput) (*mcp.CallToolResult, any, error) {
		data.Freshen(ctx, syncWait)
		status, err := data.Status(ctx)
		if err != nil {
			return nil, nil, err
		}
		if status.Link == health.NotLinked && len(status.Ranges) == 0 {
			return nil, nil, errors.New(notLinked)
		}
		started := time.Now()
		result, err := sandbox.Run(ctx, in.Code, functionNames(), func(name string, args json.RawMessage) (any, error) {
			return call(ctx, data, name, args)
		})
		slog.InfoContext(ctx, "mcp script", "token", auth.CurrentToken(ctx).Name, "code", in.Code,
			"ms", time.Since(started).Milliseconds(), "chars", len(result), "error", err)
		if err != nil {
			return nil, nil, err
		}

		answer := text(result)
		for _, note := range []string{staleness(status, date.Now(ctx), data.SyncAfter), ending(status, date.Now(ctx))} {
			if note != "" {
				answer.Content = append(answer.Content, &mcp.TextContent{Text: note})
			}
		}

		return answer, nil, nil
	})

	if auth.TokenCan(ctx, ScopeSync) {
		mcp.AddTool(server, &mcp.Tool{
			Name:        "sync",
			Title:       "Fetch new data from Huawei",
			Description: "Copy the newest data from Huawei's cloud. run_script already fetches new data when the saved data is old, so call this only when run_script shows something missing or the user wants older days fetched again. Takes up to a minute.",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: closed, IdempotentHint: true},
			InputSchema: json.RawMessage(`{"type":"object","properties":{"days":{"type":"integer","minimum":1,"maximum":90,"description":"Days of summaries to fetch again. Omit to fetch what is new."}},"additionalProperties":false}`),
		}, func(_ context.Context, _ *mcp.CallToolRequest, in syncInput) (*mcp.CallToolResult, health.Run, error) {
			run, err := data.Sync(ctx, health.SyncOptions{Days: in.Days})

			return nil, run, err
		})
	}

	return server
}

const notLinked = "No Huawei account is linked, so there is no data yet. Connect one on the server's web page."

// staleness warns when the newest data may be older than the user expects.
func staleness(status health.Status, now time.Time, after time.Duration) string {
	switch {
	case status.Link == health.LinkExpired:
		return "Note: the Huawei sign-in expired, so no new data arrives. Sign in to Huawei again on the server's web page."
	case status.SyncedAt != nil && now.Sub(*status.SyncedAt) > 24*time.Hour:
		return fmt.Sprintf("Note: the data was last synced %d days ago.", int(now.Sub(*status.SyncedAt).Hours()/24))
	case status.SyncedAt != nil && after > 0 && now.Sub(*status.SyncedAt) > after:
		// Freshen ran first, so newer data is still on its way or could not be fetched.
		return fmt.Sprintf("Note: newer data could not be fetched in time. This was synced %d minutes ago.", int(now.Sub(*status.SyncedAt).Minutes()))
	}

	return ""
}

// ending warns while there is still time to renew the sign-in without a gap.
func ending(status health.Status, now time.Time) string {
	if !status.EndsSoon(now) {
		return ""
	}

	return "Note: the Huawei sign-in ends on " + status.ExpiresAt.Format("2 January") + ". Ask the user to sign in to Huawei again on the server's web page."
}

func text(content string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: content}}}
}
