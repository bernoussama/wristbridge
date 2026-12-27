package health

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/huawei"
)

const (
	defaultDays = 7
	maxPoints   = 50_000
)

// Query is the options object that every read accepts.
type Query struct {
	Days  int    `json:"days"`
	From  string `json:"from"`
	To    string `json:"to"`
	Type  string `json:"type"`
	Key   string `json:"key"`
	Track bool   `json:"track"`
}

type period struct {
	from, to       string // Inclusive dates.
	startMs, endMs int64  // Start inclusive, end exclusive.
}

func (s Service) period(ctx context.Context, q Query) (period, error) {
	now := date.Now(ctx).In(s.Zone)
	to := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.Zone)
	if q.To != "" {
		var err error
		if to, err = time.ParseInLocation(time.DateOnly, q.To, s.Zone); err != nil {
			return period{}, fmt.Errorf("to must be a YYYY-MM-DD date, got %q", q.To)
		}
	}
	if q.Days < 0 {
		return period{}, fmt.Errorf("days must be positive, got %d", q.Days)
	}
	days := q.Days
	if days == 0 {
		days = defaultDays
	}
	from := to.AddDate(0, 0, 1-days)
	if q.From != "" {
		if q.Days != 0 {
			return period{}, fmt.Errorf("pass days or from, not both")
		}
		var err error
		if from, err = time.ParseInLocation(time.DateOnly, q.From, s.Zone); err != nil {
			return period{}, fmt.Errorf("from must be a YYYY-MM-DD date, got %q", q.From)
		}
	}
	if from.After(to) {
		return period{}, fmt.Errorf("from is after to")
	}

	return period{
		from.Format(time.DateOnly), to.Format(time.DateOnly),
		from.UnixMilli(), to.AddDate(0, 0, 1).UnixMilli(),
	}, nil
}

type DeviceRow struct {
	Code string  `json:"code" db:"device_code"`
	Name *string `json:"name,omitempty" db:"name"`
	Type *string `json:"type,omitempty" db:"product_type"`
}

func (s Service) Devices(ctx context.Context, _ Query) ([]DeviceRow, error) {
	return db.Select[DeviceRow](ctx, "select device_code, name, product_type from devices order by device_code")
}

type ActivityDay struct {
	Date         string   `json:"date" db:"date"`
	Steps        *float64 `json:"steps,omitempty" db:"steps"`
	DistanceM    *float64 `json:"distanceM,omitempty" db:"distance_m"`
	Kcal         *float64 `json:"kcal,omitempty" db:"kcal"`
	ActiveMin    *float64 `json:"activeMin,omitempty" db:"active_min"`
	WalkMin      *float64 `json:"walkMin,omitempty" db:"walk_min"`
	ActiveHours  *float64 `json:"activeHours,omitempty" db:"active_hours"`
	IntensityMin *float64 `json:"intensityMin,omitempty" db:"intensity_min"`
	StepGoal     *float64 `json:"stepGoal,omitempty" db:"step_goal"`
	Floors       *float64 `json:"floors,omitempty" db:"floors"`
}

func (s Service) ActivityDays(ctx context.Context, q Query) ([]ActivityDay, error) {
	p, err := s.period(ctx, q)
	if err != nil {
		return nil, err
	}

	return db.Select[ActivityDay](ctx, "select * from daily_activity where date between ? and ? order by date", p.from, p.to)
}

type HeartRate struct {
	Resting    *float64 `json:"resting,omitempty" db:"hr_resting"`
	RestingAvg *float64 `json:"restingAvg,omitempty" db:"hr_resting_avg"`
	Min        *float64 `json:"min,omitempty" db:"hr_min"`
	Max        *float64 `json:"max,omitempty" db:"hr_max"`
	Last       *float64 `json:"last,omitempty" db:"hr_last"`
}

type Sleep struct {
	TotalMin      *float64 `json:"totalMin,omitempty" db:"sleep_total_min"`
	DeepMin       *float64 `json:"deepMin,omitempty" db:"sleep_deep_min"`
	LightMin      *float64 `json:"lightMin,omitempty" db:"sleep_light_min"`
	RemMin        *float64 `json:"remMin,omitempty" db:"sleep_rem_min"`
	AwakeMin      *float64 `json:"awakeMin,omitempty" db:"sleep_awake_min"`
	NapMin        *float64 `json:"napMin,omitempty" db:"sleep_nap_min"`
	Score         *float64 `json:"score,omitempty" db:"sleep_score"`
	EfficiencyPct *float64 `json:"efficiencyPct,omitempty" db:"sleep_efficiency_pct"`
	LatencyMin    *float64 `json:"latencyMin,omitempty" db:"sleep_latency_min"`
	WakeUps       *float64 `json:"wakeUps,omitempty" db:"sleep_wake_ups"`
	HrAvg         *float64 `json:"hrAvg,omitempty" db:"sleep_hr_avg"`
	HrvMs         *float64 `json:"hrvMs,omitempty" db:"sleep_hrv_ms"`
	Spo2Pct       *float64 `json:"spo2Pct,omitempty" db:"sleep_spo2_pct"`
	BreathRateAvg *float64 `json:"breathRateAvg,omitempty" db:"sleep_breath_rate_avg"`
	FellAsleep    *string  `json:"fellAsleep,omitempty" db:"sleep_fell_asleep"`
	WokeUp        *string  `json:"wokeUp,omitempty" db:"sleep_woke_up"`
	WentToBed     *string  `json:"wentToBed,omitempty" db:"sleep_went_to_bed"`
	GotOutOfBed   *string  `json:"gotOutOfBed,omitempty" db:"sleep_got_out_of_bed"`
}

type Stress struct {
	Avg          *float64 `json:"avg,omitempty" db:"stress_avg"`
	Min          *float64 `json:"min,omitempty" db:"stress_min"`
	Max          *float64 `json:"max,omitempty" db:"stress_max"`
	Last         *float64 `json:"last,omitempty" db:"stress_last"`
	Measurements *float64 `json:"measurements,omitempty" db:"stress_measurements"`
}

type Spo2 struct {
	Avg  *float64 `json:"avg,omitempty" db:"spo2_avg"`
	Min  *float64 `json:"min,omitempty" db:"spo2_min"`
	Max  *float64 `json:"max,omitempty" db:"spo2_max"`
	Last *float64 `json:"last,omitempty" db:"spo2_last"`
}

// HealthDay embeds its groups so their columns scan from one row, while the
// json tags still nest them.
type HealthDay struct {
	Date         string `json:"date" db:"date"`
	HeartRate    `json:"heartRate"`
	Sleep        `json:"sleep"`
	Stress       `json:"stress"`
	Spo2         `json:"spo2"`
	IntensityMin *float64 `json:"intensityMin,omitempty" db:"intensity_mod_high_min"`
}

func (s Service) HealthDays(ctx context.Context, q Query) ([]HealthDay, error) {
	p, err := s.period(ctx, q)
	if err != nil {
		return nil, err
	}

	return db.Select[HealthDay](ctx, "select * from daily_health where date between ? and ? order by date", p.from, p.to)
}

type WorkoutRow struct {
	ID           string        `json:"id" db:"id"`
	Sport        string        `json:"sport" db:"sport"`
	Start        string        `json:"start" db:"start_iso"`
	End          string        `json:"end" db:"end_iso"`
	DurationMin  float64       `json:"durationMin" db:"duration_min"`
	DistanceKm   *float64      `json:"distanceKm,omitempty" db:"distance_km"`
	Steps        *float64      `json:"steps,omitempty" db:"steps"`
	Kcal         *float64      `json:"kcal,omitempty" db:"kcal"`
	AvgHr        *float64      `json:"avgHr,omitempty" db:"avg_hr"`
	MaxHr        *float64      `json:"maxHr,omitempty" db:"max_hr"`
	PaceSecPerKm *float64      `json:"paceSecPerKm,omitempty" db:"avg_pace_sec_km"`
	Splits       []split       `json:"splits,omitempty" db:"-"`
	Track        *workoutTrack `json:"track,omitempty" db:"-"`
	SplitsJSON   *string       `json:"-" db:"splits_json"`
}

type split struct {
	DistanceM    int64   `json:"distanceM"`
	PaceSecPerKm float64 `json:"paceSecPerKm"`
}

type trackSample struct {
	T     string  `json:"t"`
	Value float64 `json:"value"`
}

type trackPoint struct {
	T    string   `json:"t,omitempty"`
	Lat  float64  `json:"lat"`
	Lon  float64  `json:"lon"`
	AltM *float64 `json:"altM,omitempty"`
}

type workoutTrack struct {
	HeartRate []trackSample `json:"heartRate"`
	Cadence   []trackSample `json:"cadence"`
	Altitude  []trackSample `json:"altitude"`
	Route     []trackPoint  `json:"route"`
}

func (s Service) workouts(ctx context.Context, q Query, source huawei.Source) ([]WorkoutRow, error) {
	p, err := s.period(ctx, q)
	if err != nil {
		return nil, err
	}
	workouts, err := db.Select[WorkoutRow](ctx,
		"select * from workouts where source = ? and start_ms >= ? and start_ms < ? order by start_ms", string(source), p.startMs, p.endMs)
	if err != nil {
		return nil, err
	}
	for i := range workouts {
		if text := workouts[i].SplitsJSON; text != nil {
			var splits []huawei.Split
			if err := json.Unmarshal([]byte(*text), &splits); err != nil {
				return nil, err
			}
			for _, one := range splits {
				workouts[i].Splits = append(workouts[i].Splits, split{one.DistanceM, one.PaceSecKm})
			}
		}
	}

	return workouts, nil
}

func (s Service) DetectedWorkouts(ctx context.Context, q Query) ([]WorkoutRow, error) {
	return s.workouts(ctx, q, huawei.Detected)
}

func (s Service) RecordedWorkouts(ctx context.Context, q Query) ([]WorkoutRow, error) {
	workouts, err := s.workouts(ctx, q, huawei.Recorded)
	if err != nil || !q.Track {
		return workouts, err
	}
	for i := range workouts {
		raw, err := db.SelectOne[string](ctx, "select raw_json from workout_paths where id = ?", workouts[i].ID)
		if err != nil {
			return nil, err
		}
		var record huawei.Record
		if err := json.Unmarshal([]byte(raw), &record); err != nil {
			return nil, err
		}
		workouts[i].Track = s.track(huawei.ParseTrack(record))
	}

	return workouts, nil
}

func (s Service) track(track huawei.Track) *workoutTrack {
	local := func(ms int64) string { return time.UnixMilli(ms).In(s.Zone).Format("2006-01-02T15:04:05-07:00") }
	samples := func(in []huawei.TrackSample) []trackSample {
		out := make([]trackSample, len(in))
		for i, sample := range in {
			out[i] = trackSample{local(sample.AtMs), sample.Value}
		}

		return out
	}
	route := make([]trackPoint, len(track.Points))
	for i, point := range track.Points {
		route[i] = trackPoint{Lat: point.Lat, Lon: point.Lon, AltM: point.AltM}
		if point.AtMs != nil {
			route[i].T = local(*point.AtMs)
		}
	}

	return &workoutTrack{samples(track.HeartRate), samples(track.Cadence), samples(track.Altitude), route}
}

type BodyRow struct {
	At               string   `json:"t" db:"measured_at_iso"`
	WeightKg         *float64 `json:"weightKg,omitempty" db:"weight_kg"`
	Bmi              *float64 `json:"bmi,omitempty" db:"bmi"`
	BodyFatPct       *float64 `json:"bodyFatPct,omitempty" db:"body_fat_pct"`
	FatMassKg        *float64 `json:"fatMassKg,omitempty" db:"fat_mass_kg"`
	SkeletalMuscleKg *float64 `json:"skeletalMuscleKg,omitempty" db:"skeletal_muscle_kg"`
	WaterPct         *float64 `json:"waterPct,omitempty" db:"water_pct"`
	BoneMassKg       *float64 `json:"boneMassKg,omitempty" db:"bone_mass_kg"`
	VisceralFat      *float64 `json:"visceralFat,omitempty" db:"visceral_fat_level"`
	BmrKcal          *float64 `json:"bmrKcal,omitempty" db:"bmr_kcal"`
	Unassigned       bool     `json:"unassigned" db:"unassigned"`
}

func (s Service) Body(ctx context.Context, q Query) ([]BodyRow, error) {
	p, err := s.period(ctx, q)
	if err != nil {
		return nil, err
	}

	return db.Select[BodyRow](ctx,
		"select * from body_measurements where measured_at_ms >= ? and measured_at_ms < ? order by measured_at_ms", p.startMs, p.endMs)
}

type Coverage struct {
	ID       int64           `json:"id" db:"type_id"`
	Type     string          `json:"type" db:"type_name"`
	Category huawei.Category `json:"-" db:"category"`
	Function string          `json:"fn" db:"-"`
	Count    int64           `json:"count" db:"count"`
	From     string          `json:"from" db:"first"`
	To       string          `json:"to" db:"last"`
}

const (
	FnPoints    = "healthDataByVersion"
	FnSequences = "sampleSequenceByVersion"
	FnSports    = "sportsDataByVersion"
)

// Coverage says which series have data, and for which dates.
func (s Service) Coverage(ctx context.Context, _ Query) ([]Coverage, error) {
	series, err := db.Select[Coverage](ctx, `
		select type_id, type_name, category, count(*) as count,
			coalesce(substr(min(start_iso), 1, 10), '') as first, coalesce(substr(max(start_iso), 1, 10), '') as last
		from health_points group by type_id, type_name, category order by type_name`)
	for i := range series {
		switch {
		case series[i].ID == huawei.SportSegments:
			series[i].Function = FnSports
		case series[i].Category == huawei.Sequences:
			series[i].Function = FnSequences
		default:
			series[i].Function = FnPoints
		}
	}

	return series, err
}

type PointRow struct {
	T     string          `json:"t" db:"start_iso"`
	End   *string         `json:"end,omitempty" db:"end_iso"`
	Key   *string         `json:"key,omitempty" db:"sample_key"`
	Value *float64        `json:"value,omitempty" db:"value_num"`
	Data  json.RawMessage `json:"data,omitempty" db:"-"`
	Text  *string         `json:"-" db:"value_text"`
	Raw   *string         `json:"-" db:"raw_json"`
}

func (s Service) HealthPoints(ctx context.Context, q Query) ([]PointRow, error) {
	return s.seriesPoints(ctx, q, huawei.Points)
}

func (s Service) SequencePoints(ctx context.Context, q Query) ([]PointRow, error) {
	return s.seriesPoints(ctx, q, huawei.Sequences)
}

func (s Service) SportSegments(ctx context.Context, q Query) ([]PointRow, error) {
	return s.points(ctx, q, huawei.SportSegments, "null")
}

func (s Service) seriesPoints(ctx context.Context, q Query, category huawei.Category) ([]PointRow, error) {
	var names []string
	for _, series := range huawei.AllSeries {
		if series.Category != category {
			continue
		}
		if strings.EqualFold(series.Name, q.Type) {
			raw := "null"
			if category == huawei.Sequences {
				raw = "raw_json"
			}

			return s.points(ctx, q, series.ID, raw)
		}
		names = append(names, series.Name)
	}

	return nil, fmt.Errorf("unknown type %q; use one of %s", q.Type, strings.Join(names, ", "))
}

func (s Service) points(ctx context.Context, q Query, id int64, raw string) ([]PointRow, error) {
	p, err := s.period(ctx, q)
	if err != nil {
		return nil, err
	}
	points, err := db.Select[PointRow](ctx, `
		select start_iso, nullif(end_iso, start_iso) as end_iso, sample_key, value_num, value_text, `+raw+` as raw_json
		from health_points
		where type_id = ? and start_ms >= ? and start_ms < ? and (? = '' or sample_key = ?)
		order by start_ms limit ?`, id, p.startMs, p.endMs, q.Key, q.Key, maxPoints+1)
	if err != nil {
		return nil, err
	}
	if len(points) > maxPoints {
		return nil, fmt.Errorf("more than %d points between %s and %s; ask for fewer days at a time", maxPoints, p.from, p.to)
	}
	for i := range points {
		for _, text := range []*string{points[i].Raw, points[i].Text} {
			if text != nil && json.Valid([]byte(*text)) {
				points[i].Data = json.RawMessage(*text)
				break
			}
		}
	}

	return points, nil
}
