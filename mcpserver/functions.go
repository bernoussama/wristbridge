package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/health"
)

// function is one read that scripts can call, with the docs that search_docs shows.
type function struct {
	name    string
	options string
	summary string
	returns string
	example string
	call    func(s health.Service, ctx context.Context, q health.Query) (any, error)
}

// dated are the functions whose dates health.Status reports.
var dated = []string{"healthStat", "sportsStat", "motionPath", "sportsDetail", "healthData"}

const periodOptions = "days?: number, from?: 'YYYY-MM-DD', to?: 'YYYY-MM-DD'"

var functions = []function{
	{
		name: "healthStat", options: periodOptions,
		summary: "One row per day with sleep, heart rate, HRV, stress, and blood oxygen (SpO2). Start here for health questions.",
		returns: `[{ date, sleep: { totalMin, deepMin, lightMin, remMin, awakeMin, napMin, score (0-100), efficiencyPct, latencyMin, wakeUps, hrAvg (bpm), hrvMs, spo2Pct, breathRateAvg (per min), fellAsleep, wokeUp, wentToBed, gotOutOfBed (ISO times) }, heartRate: { resting, restingAvg, min, max, last (bpm) }, stress: { avg, min, max, last (1-99, higher is more stressed), measurements }, spo2: { avg, min, max, last (%) }, intensityMin }]
Sleep belongs to the date of waking up. All durations are minutes.`,
		example: `async () => (await huawei.healthStat({ days: 14 })).map(d => ({ date: d.date, deep: d.sleep.deepMin, hrv: d.sleep.hrvMs }))`,
		call:    read(health.Service.HealthDays),
	},
	{
		name: "sportsStat", options: periodOptions,
		summary: "One row per day with activity totals: steps, distance, calories, active hours, floors.",
		returns: `[{ date, steps, distanceM (meters), kcal (active calories), activeMin, walkMin, activeHours, intensityMin (moderate to high intensity minutes), stepGoal, floors }]
Today's row is partial until the day ends.`,
		example: `async () => { const days = await huawei.sportsStat({ days: 30 }); return { avgSteps: Math.round(days.reduce((sum, d) => sum + (d.steps ?? 0), 0) / days.length) } }`,
		call:    read(health.Service.ActivityDays),
	},
	{
		name: "motionPath", options: periodOptions + ", track?: boolean",
		summary: "Workouts and runs the user recorded on the watch or phone, with splits. track: true adds heart rate, cadence (steps per min), altitude (m), and GPS route samples.",
		returns: `[{ id, sport, start, end (ISO), durationMin, distanceKm, steps, kcal, avgHr, maxHr (bpm), paceSecPerKm, splits: [{ distanceM (cumulative), paceSecPerKm }], track?: { heartRate: [{ t, value }], cadence: [{ t, value }], altitude: [{ t, value }], route: [{ t, lat, lon, altM }] } }]`,
		example: `async () => (await huawei.motionPath({ days: 30 })).map(w => ({ sport: w.sport, start: w.start, km: w.distanceKm, avgHr: w.avgHr }))`,
		call:    read(health.Service.RecordedWorkouts),
	},
	{
		name: "sportsDetail", options: periodOptions,
		summary: "Exercise sessions the watch detected by itself, at least 5 minutes long. Recorded workouts are in motionPath and never appear here.",
		returns: `[{ id, sport, start, end (ISO), durationMin, distanceKm, steps, kcal }]`,
		example: `async () => huawei.sportsDetail({ days: 30 })`,
		call:    read(health.Service.DetectedWorkouts),
	},
	{
		name: "healthData", options: periodOptions,
		summary: "Smart-scale weigh-ins: weight and body composition.",
		returns: `[{ t (ISO), weightKg, bmi, bodyFatPct, fatMassKg, skeletalMuscleKg, waterPct, boneMassKg, visceralFat, bmrKcal, unassigned (true when the scale didn't know who stood on it) }]`,
		example: `async () => (await huawei.healthData({ days: 90 })).map(m => [m.t, m.weightKg])`,
		call:    read(health.Service.Body),
	},
	{
		name: "healthDataByVersion", options: "type: string, key?: string, " + periodOptions,
		summary: "Raw samples through the day for one type, such as HEART_RATE, STRESS, HEART_RATE_VARIABILITY, BLOOD_OXYGEN_SATURATION, PROFESSIONAL_SLEEP (sleep stage by minute), VO2MAX, or EMOTION. key filters by the sample's key.",
		returns: `[{ t, end? (ISO), key, value, data? }]
value is the reading: HEART_RATE bpm, STRESS score 1-99, HEART_RATE_VARIABILITY RMSSD in ms, BLOOD_OXYGEN_SATURATION %, ALTITUDE m, VO2MAX ml/kg/min, BASAL_METABOLISM kcal per day. data holds Huawei's full object when there is one. HEART_RATE keys: DATA_POINT_DYNAMIC_HEARTRATE and DATA_POINT_REST_HEARTRATE. PROFESSIONAL_SLEEP has no value; its key is the stage of that minute: PROFESSIONAL_SLEEP_DEEP, _SHALLOW, _DREAM, _WAKE, or _NOON (nap).
Aggregate these in the script; a day has hundreds of samples.`,
		example: `async () => { const points = await huawei.healthDataByVersion({ type: 'HEART_RATE', days: 3 }); const byHour = {}; for (const p of points) (byHour[p.t.slice(0, 13)] ??= []).push(p.value); return Object.entries(byHour).map(([hour, v]) => [hour, Math.min(...v), Math.max(...v)]) }`,
		call:    read(health.Service.HealthPoints),
	},
	{
		name: "sampleSequenceByVersion", options: "type: string, " + periodOptions,
		summary: "Raw sequences for one type: EXTENDED_WORKOUTS, ONE_SECOND_SPORT_DATA (running form), ARRHYTHMIA_PPG, or RRI (beat-to-beat intervals). Huawei's own encoding, rarely needed.",
		returns: `[{ t, end? (ISO), key, data: { summaryData, detailData, ... } }]. summaryData and detailData are strings in Huawei's format.`,
		example: `async () => (await huawei.sampleSequenceByVersion({ type: 'RRI', days: 1 })).length`,
		call:    read(health.Service.SequencePoints),
	},
	{
		name: "sportsDataByVersion", options: "key?: string, " + periodOptions,
		summary: "Steps per minute of movement, split by activity. Use it for the time of day of walking or stairs.",
		returns: `[{ t, end (ISO), key (walking, running, stairs, hill, ...), value (steps) }]`,
		example: `async () => { const hours = {}; for (const p of await huawei.sportsDataByVersion({ days: 7 })) { const h = p.t.slice(11, 13); hours[h] = (hours[h] ?? 0) + (p.value ?? 0) } return hours }`,
		call:    read(health.Service.SportSegments),
	},
	{
		name:    "syncVersions",
		summary: "Which raw series have data, how many samples, and for which dates.",
		returns: `[{ id, type, fn (the function that reads it), count, from, to (dates) }]`,
		example: `async () => huawei.syncVersions()`,
		call:    read(health.Service.Coverage),
	},
	{
		name:    "bindDevices",
		summary: "The watches, phones, and scales linked to the account.",
		returns: `[{ code, name, type }]`,
		example: `async () => huawei.bindDevices()`,
		call:    read(health.Service.Devices),
	},
}

func read[T any](query func(health.Service, context.Context, health.Query) ([]T, error)) func(health.Service, context.Context, health.Query) (any, error) {
	return func(s health.Service, ctx context.Context, q health.Query) (any, error) {
		rows, err := query(s, ctx, q)
		if rows == nil {
			rows = []T{}
		}

		return rows, err
	}
}

func functionNames() []string {
	names := make([]string, len(functions))
	for i, f := range functions {
		names[i] = f.name
	}

	return names
}

func call(ctx context.Context, s health.Service, name string, args json.RawMessage) (any, error) {
	for _, f := range functions {
		if f.name != name {
			continue
		}
		var query health.Query
		decoder := json.NewDecoder(bytes.NewReader(args))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&query); err != nil {
			return nil, fmt.Errorf("bad options: %w; expected %s", err, f.signature())
		}

		return f.call(s, ctx, query)
	}

	return nil, fmt.Errorf("unknown function %q", name)
}

func (f function) signature() string {
	if f.options == "" {
		return "huawei." + f.name + "()"
	}

	return "huawei." + f.name + "({ " + f.options + " })"
}

// matching returns the functions whose docs mention any word of query, best first,
// or all of them when none does.
func matching(query string) []function {
	words := strings.Fields(strings.ToLower(query))
	var best []function
	for hits := len(words); hits > 0; hits-- {
		for _, f := range functions {
			text := strings.ToLower(f.name + " " + f.summary + " " + f.returns)
			count := 0
			for _, word := range words {
				if strings.Contains(text, word) {
					count++
				}
			}
			if count == hits {
				best = append(best, f)
			}
		}
	}
	if best == nil {
		return functions
	}

	return best[:min(3, len(best))]
}

func docs(query string, status health.Status, coverage []health.Coverage, now time.Time) string {
	var out strings.Builder
	fmt.Fprintf(&out, "It is %s in %s, the user's time zone. All dates and times are already local to it. Without days or from, functions return the last 7 days including today. Fields that were not measured are missing.\n",
		now.Format("Monday 2006-01-02 15:04"), now.Location())
	switch {
	case status.Link == health.NotLinked && len(status.Ranges) == 0:
		fmt.Fprintln(&out, notLinked)
	case status.SyncedAt == nil:
		fmt.Fprintln(&out, "No sync from Huawei has finished yet.")
	default:
		fmt.Fprintf(&out, "Last sync from Huawei: %s.\n", status.SyncedAt.In(now.Location()).Format("2006-01-02 15:04"))
	}
	if note := staleness(status, now, 0); note != "" {
		fmt.Fprintln(&out, note)
	}
	found := matching(query)
	for _, f := range found {
		fmt.Fprintf(&out, "\n## %s\n%s\nReturns %s\nExample: %s\n", f.signature(), f.summary, f.returns, f.example)
		if dates, ok := status.Ranges[f.name]; ok {
			fmt.Fprintf(&out, "Data from %s to %s\n", dates.From, dates.To)
		} else if slices.Contains(dated, f.name) {
			fmt.Fprintln(&out, "No data yet")
		}
		var series []string
		for _, c := range coverage {
			if c.Function == f.name && c.Function != health.FnSports {
				series = append(series, fmt.Sprintf("%s (%s to %s)", c.Type, c.From, c.To))
			}
		}
		if len(series) > 0 {
			fmt.Fprintf(&out, "Types with data: %s\n", strings.Join(series, ", "))
		}
	}
	if len(found) < len(functions) {
		fmt.Fprintf(&out, "\nAll functions: %s\n", strings.Join(functionNames(), ", "))
	}

	return out.String()
}
