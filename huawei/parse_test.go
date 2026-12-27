package huawei

import (
	"testing"
	"time"
)

func payload(t *testing.T, text string) Record {
	t.Helper()
	value, err := decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}

	return object(value)
}

func equal[T comparable](t *testing.T, what string, got *T, want T) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s = %v, want %v", what, orEmpty(got), want)
	}
}

func TestDailyActivityPrefersTheAggregateRow(t *testing.T) {
	days := ParseDailyActivity(payload(t, `{"sportStat": [
		{"recordDay": 20261224, "sportType": 4, "sportBasicInfo": {"steps": 3000}},
		{"recordDay": 20261224, "sportType": 0, "sportBasicInfo": {"steps": 8500, "calorie": 412500, "floor": 12}},
		{"recordDay": 20261224, "sportType": 5, "sportBasicInfo": {"steps": 5000}}
	]}`), time.UTC)
	if len(days) != 1 || days[0].Date != "2026-12-24" {
		t.Fatalf("got %+v", days)
	}
	equal(t, "steps", days[0].Steps, 8500)
	equal(t, "kcal", days[0].Kcal, 412.5)
	equal(t, "floors", days[0].Floors, 12)
}

func TestDailyHealthSkipsUnmeasuredValues(t *testing.T) {
	days := ParseDailyHealth(payload(t, `{
		"heartRateTotal": [{"recordDay": 20261224, "heartRateBasic": {"lastRestHeartRate": 54, "avgRestingHeartRate": 0, "lastHeartRate": -1}}],
		"professionalSleepTotal": [{"recordDay": 20261224, "professionalSleep":
			{"deepSleepTime": 0, "dayDeepDurationN3": 100, "lastAvgHrv": 62.55, "fallAsleepTime": 1798067700000}}]
	}`), time.UTC)
	if len(days) != 1 {
		t.Fatalf("got %+v", days)
	}
	want := map[string]any{
		"hr_resting": 54.0, "sleep_deep_min": 100.0, "sleep_hrv_ms": 62.5, "sleep_fell_asleep": "2026-12-23T23:15:00+00:00",
	}
	if len(days[0].Metrics) != len(want) {
		t.Errorf("got %v", days[0].Metrics)
	}
	for column, value := range want {
		if days[0].Metrics[column] != value {
			t.Errorf("%s = %v, want %v", column, days[0].Metrics[column], value)
		}
	}
}

func TestDetectedWorkoutsAreStitched(t *testing.T) {
	minute := func(sport, at int, device string, distance int) Record {
		return payload(t, JSON(Record{
			"sportType": sport, "startTime": 1798095600000 + at*60_000, "endTime": 1798095600000 + (at+1)*60_000, "deviceCode": device,
			"sportBasicInfos": []Record{{"steps": 160, "distance": distance, "calorie": 12500, "duration": 1}},
		}))
	}
	records := []Record{
		minute(5, 0, "watch", 90), // All-day walking isn't a workout.
		minute(4, 0, "phone", 0),
		minute(4, 0, "watch", 200), // The same minute with more distance wins.
		minute(4, 10, "watch", 250),
		minute(4, 55, "watch", 180), // Too late to join the first run.
	}

	workouts := ParseDetected(records, time.UTC, 0)
	if len(workouts) != 2 {
		t.Fatalf("got %d workouts", len(workouts))
	}
	first := workouts[0]
	if first.ID != "4:1798095600000" || first.Sport != "running" || first.DurationMin != 2 || first.Segments != 2 {
		t.Errorf("got %+v", first)
	}
	equal(t, "distance", first.DistanceKm, 0.45)
	equal(t, "kcal", first.Kcal, 25)
	equal(t, "device", first.Device, "watch")

	if short := ParseDetected(records, time.UTC, 5); len(short) != 0 {
		t.Errorf("kept %d workouts under 5 minutes", len(short))
	}
	if kept := WithoutOverlap(workouts, []Window{{first.EndMs + 60_000, first.EndMs + 120_000}}); len(kept) != 1 {
		t.Errorf("kept %d workouts, want only the one that doesn't overlap", len(kept))
	}
}

func TestRecordedWorkoutReadsItsTrack(t *testing.T) {
	workouts := ParseRecorded([]Record{payload(t, `{
		"recordId": "abc/def=", "sportType": 4, "startTime": 1797613200000, "endTime": 1797615700000,
		"totalTime": 2500000, "totalDistance": 4000, "totalCalories": 300000,
		"attribute": "HW_EXT_TRACK_DETAIL@istp=lbs;k=0;lat=48.85;lon=2.35;alt=10.5;t=1.797613273E9;\ntp=lbs;k=1;lat=90.0;lon=-80.0;t=1.797613274E9;\ntp=h-r;k=1797613201000;v=140;\ntp=h-r;k=1797613202000;v=161;\ntp=pm2;d=1000;p=504.0;\n"
	}`)}, time.UTC)
	if len(workouts) != 1 {
		t.Fatalf("got %+v", workouts)
	}
	run := workouts[0]
	if run.ID != "abc_def=" || run.DurationMin != 42 || !run.HasRoute || run.Raw["attribute"] != nil {
		t.Errorf("got %+v", run)
	}
	equal(t, "pace", run.AvgPaceSecKm, 625)
	equal(t, "average heart rate", run.AvgHR, 150)
	equal(t, "max heart rate", run.MaxHR, 161)
	if len(run.Splits) != 1 || run.Splits[0] != (Split{1000, 504}) {
		t.Errorf("splits = %v", run.Splits)
	}

	indoor := ParseTrack(payload(t, `{"paceMap": {"20000000": 860, "10000000": 804}}`))
	if len(indoor.Splits) != 2 || indoor.Splits[0] != (Split{1000, 804}) {
		t.Errorf("indoor splits = %v", indoor.Splits)
	}
}

func TestBodyMeasurements(t *testing.T) {
	sample := func(at int, value string) Record {
		return Record{"key": "WEIGHT_BODYFAT_BROAD", "startTime": at, "value": value}
	}
	record := payload(t, JSON(Record{"samplePoints": []Record{
		sample(1796108400000, `{"bodyWeight": 80, "height": 180, "age": 30, "gender": 1}`),
		sample(1796108460000, `{"bodyWeight": 80, "bodyFatRate": 20, "bodyFat": 16, "skeletalMusclelMass": 36.2, "proteinRate": 12, "height": 180, "age": 30, "gender": 1, "pole": 2, "rightArmMuscleMass": 3.5}`),
		sample(1796108520000, `{"bodyWeight": 65, "conflictFlag": 3, "height": 165}`),
	}}))

	got := ParseBody([]Record{record}, time.UTC)
	if len(got) != 2 {
		t.Fatalf("got %d measurements, want the repeated weigh-in merged", len(got))
	}
	first := got[0]
	if first.ID != "1796108460000:80:180" || !first.FullAnalysis || first.Unassigned || !got[1].Unassigned {
		t.Errorf("got %+v", got)
	}
	for column, want := range map[string]float64{"skeletal_muscle_kg": 36.2, "fat_free_mass_kg": 64, "protein_pct": 15} {
		if first.Values[column] != want {
			t.Errorf("%s = %v, want %v", column, first.Values[column], want)
		}
	}
	equal(t, "right arm muscle", first.Segments["right_arm"].MuscleKg, 3.5)
}

func TestPointValuesAndUnits(t *testing.T) {
	for _, test := range []struct {
		id    int64
		value string
		want  float64
		unit  string
	}{
		{7, "91.0", 91, "bpm"},
		{11, `{"score":45}`, 45, "score"},
		{16, `{"avgSaturation":99.0}`, 99, "%"},
		{500018, `{"basalMetabolism":1800000}`, 1800, "kcal"},
	} {
		points := ParsePoints(rows(payload(t, JSON(Record{
			"detailInfos": []Record{{"startTime": 1798302000000, "samplePoints": []Record{{"key": "K", "value": test.value, "unit": "0"}}}},
			"deleteInfos": []Record{{"samplePoints": []Record{{"key": "K", "value": 1}}}},
		}))), Series{ID: test.id}, time.UTC)
		if len(points) != 1 {
			t.Fatalf("got %d points, want the deleted one ignored", len(points))
		}
		equal(t, "value", points[0].Value, test.want)
		equal(t, "unit", points[0].Unit, test.unit)
	}
}
