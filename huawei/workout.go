package huawei

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Split struct {
	DistanceM int64   `json:"distance_m"`
	PaceSecKm float64 `json:"pace_sec_km"`
}

type TrackPoint struct {
	AtMs *int64   `json:"t_ms"`
	Lat  float64  `json:"lat"`
	Lon  float64  `json:"lon"`
	AltM *float64 `json:"alt_m"`
}

type TrackSample struct {
	AtMs  int64   `json:"t_ms"`
	Value float64 `json:"value"`
}

type Track struct {
	Points    []TrackPoint  `json:"points"`
	HeartRate []TrackSample `json:"heart_rate"`
	Cadence   []TrackSample `json:"cadence"`
	Altitude  []TrackSample `json:"altitude"`
	Splits    []Split       `json:"splits"`
}

// Source says where a workout comes from: one the user recorded on the watch or
// phone, or one stitched together from automatically detected activity.
type Source string

const (
	Recorded Source = "recorded"
	Detected Source = "detected"
)

type Workout struct {
	ID           string
	Source       Source
	SportType    int64
	Sport        string
	StartMs      int64
	EndMs        int64
	StartISO     string
	EndISO       string
	DurationMin  int64
	DurationSec  int64
	DistanceKm   *float64
	Steps        *int64
	Kcal         *float64
	AvgHR        *int64
	MaxHR        *int64
	AvgPaceSecKm *float64
	HasRoute     bool
	Splits       []Split
	Segments     int64
	Device       *string
	Raw          Record
}

func sportName(sport int64) string {
	return cmp.Or(sports[sport], fmt.Sprintf("type_%d", sport))
}

func mustISO(ms int64, zone *time.Location) string {
	if at := localISO(float64(ms), zone); at != nil {
		return *at
	}

	return ""
}

// PathID returns a stable, URL-safe id for a motion path record.
func PathID(record Record, index int) string {
	id := firstOf(record, "recordId", "dataId")
	if id == nil {
		start, _ := toInt(record["startTime"])
		sport, _ := toInt(record["sportType"])
		id = fmt.Sprintf("%d:%d:%d", start, sport, index)
	}

	return strings.NewReplacer("/", "_", " ", "_", "\t", "_", "\n", "_", "?", "_", "#", "_").Replace(Text(id))
}

// ParseTrack reads the line-based track in a motion path's attribute field.
func ParseTrack(record Record) Track {
	track := Track{Points: []TrackPoint{}, HeartRate: []TrackSample{}, Cadence: []TrackSample{}, Altitude: []TrackSample{}, Splits: []Split{}}
	paces := map[int64]float64{}

	attribute, _ := record["attribute"].(string)
	for line := range strings.Lines(strings.TrimPrefix(attribute, "HW_EXT_TRACK_DETAIL@is")) {
		fields := Record{}
		for pair := range strings.SplitSeq(strings.TrimSpace(line), ";") {
			if key, value, ok := strings.Cut(pair, "="); ok {
				fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
		if fields["tp"] == "lbs" {
			if point, ok := parseTrackPoint(fields); ok {
				track.Points = append(track.Points, point)
			}
			continue
		}
		if fields["tp"] == "pm2" {
			distance, _ := toInt(fields["d"])
			pace, _ := toFloat(fields["p"])
			if distance > 0 && pace > 0 {
				paces[distance] = round(pace, 1)
			}
			continue
		}

		at, _ := toInt(fields["k"])
		value, ok := toFloat(fields["v"])
		if !ok || at <= 1e11 {
			continue
		}
		switch sample := (TrackSample{at, value}); {
		case fields["tp"] == "h-r" && value > 0:
			track.HeartRate = append(track.HeartRate, sample)
		case fields["tp"] == "s-r" && value >= 0:
			track.Cadence = append(track.Cadence, sample)
		case fields["tp"] == "alti":
			track.Altitude = append(track.Altitude, TrackSample{at, round(value, 1)})
		}
	}

	if len(paces) == 0 {
		paces = pacesFromPaceMap(object(record["paceMap"]))
	}
	if len(paces) == 0 {
		paces = pacesFromPartTimes(object(record["partTimeMap"]))
	}
	for _, distance := range slices.Sorted(maps.Keys(paces)) {
		track.Splits = append(track.Splits, Split{distance, paces[distance]})
	}

	return track
}

func parseTrackPoint(fields Record) (TrackPoint, bool) {
	lat, okLat := toFloat(fields["lat"])
	lon, okLon := toFloat(fields["lon"])
	// Huawei writes (90, -80) and (0, 0) while the GPS has no fix.
	noFix := (lat == 90 && lon == -80) || (lat == 0 && lon == 0)
	if !okLat || !okLon || noFix || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return TrackPoint{}, false
	}

	point := TrackPoint{Lat: lat, Lon: lon}
	if alt, ok := toFloat(fields["alt"]); ok {
		point.AltM = new(round(alt, 1))
	}
	if at, _ := toFloat(fields["t"]); at > 0 {
		if at < 1e11 {
			at *= 1000
		}
		point.AtMs = new(int64(round(at, 0)))
	}

	return point, true
}

// pacesFromPaceMap reads {distance: seconds per km}. Newer watches scale the distance by 10,000.
func pacesFromPaceMap(byDistance Record) map[int64]float64 {
	paces := map[int64]float64{}
	for _, key := range slices.Sorted(maps.Keys(byDistance)) {
		distance, _ := toInt(key)
		pace, _ := toFloat(byDistance[key])
		if distance >= 10_000 {
			distance /= 10_000
		}
		if distance > 0 && pace > 0 {
			paces[distance] = round(pace, 1)
		}
	}

	return paces
}

// pacesFromPartTimes reads {km: cumulative seconds}.
func pacesFromPartTimes(byKm Record) map[int64]float64 {
	type part struct{ km, seconds float64 }
	var parts []part
	for key, value := range byKm {
		km, _ := toFloat(key)
		seconds, _ := toFloat(value)
		if km > 0 && seconds > 0 {
			parts = append(parts, part{km, seconds})
		}
	}
	slices.SortFunc(parts, func(a, b part) int { return cmp.Compare(a.km, b.km) })

	paces := map[int64]float64{}
	previous := 0.0
	for _, p := range parts {
		if delta := p.seconds - previous; delta > 0 {
			paces[int64(round(p.km*1000, 0))] = round(delta, 1)
		}
		previous = p.seconds
	}

	return paces
}

// ParseRecorded turns motion path records into recorded workouts.
func ParseRecorded(records []Record, zone *time.Location) []Workout {
	var workouts []Workout
	for index, record := range records {
		start, _ := toInt(record["startTime"])
		end, _ := toInt(record["endTime"])
		if start <= 0 || end <= 0 {
			continue
		}

		seconds := max(0, round(float64(end-start)/1000, 0))
		if total, _ := toFloat(record["totalTime"]); total > 0 {
			seconds = round(total/1000, 0)
		}
		sport, _ := toInt(record["sportType"])
		track := ParseTrack(record)
		raw := maps.Clone(record)
		delete(raw, "attribute")

		workout := Workout{
			ID:          PathID(record, index),
			Source:      Recorded,
			SportType:   sport,
			Sport:       sportName(sport),
			StartMs:     start,
			EndMs:       end,
			StartISO:    mustISO(start, zone),
			EndISO:      mustISO(end, zone),
			DurationSec: int64(seconds),
			DurationMin: int64(round(seconds/60, 0)),
			Steps:       positiveInt(record["totalSteps"]),
			HasRoute:    len(track.Points) > 0,
			Splits:      track.Splits,
			Segments:    1,
			Device:      textPtr(record["deviceCode"]),
			Raw:         raw,
		}
		if meters, _ := toFloat(record["totalDistance"]); meters > 0 {
			workout.DistanceKm = new(round(meters/1000, 2))
			if seconds > 0 {
				workout.AvgPaceSecKm = new(round(seconds/(meters/1000), 1))
			}
		}
		if calories, _ := toFloat(record["totalCalories"]); calories > 0 {
			workout.Kcal = new(round(calories/1000, 1))
		}
		if len(track.HeartRate) > 0 {
			var sum, highest float64
			for _, sample := range track.HeartRate {
				sum += sample.Value
				highest = max(highest, sample.Value)
			}
			workout.AvgHR = new(int64(round(sum/float64(len(track.HeartRate)), 0)))
			workout.MaxHR = new(int64(round(highest, 0)))
		}
		workouts = append(workouts, workout)
	}

	return workouts
}

// segment is one minute of detected activity.
type segment struct {
	startMs, endMs float64
	weight         [3]float64
	basic          Record
	record         Record
}

// ParseDetected stitches per-minute sport segments into workouts of at least
// minMinutes. When two devices report the same minute, the one with more
// distance, steps, and calories wins.
func ParseDetected(records []Record, zone *time.Location, minMinutes int64) []Workout {
	bySport := map[int64]map[int64]segment{}
	for _, record := range records {
		sport, ok := toInt(record["sportType"])
		start, _ := toFloat(record["startTime"])
		end, _ := toFloat(record["endTime"])
		if !ok || (sport >= 2 && sport <= 8 && sport != 3 && sport != 4) || start <= 0 || end <= 0 {
			continue
		}
		var basic Record
		if infos := objects(record["sportBasicInfos"]); len(infos) > 0 {
			basic = infos[0]
		}
		current := segment{startMs: start, endMs: end, basic: basic, record: record}
		for i, key := range []string{"distance", "steps", "calorie"} {
			current.weight[i], _ = toFloat(basic[key])
		}

		if bySport[sport] == nil {
			bySport[sport] = map[int64]segment{}
		}
		minute := int64(start) / time.Minute.Milliseconds()
		if existing, seen := bySport[sport][minute]; !seen || slices.Compare(current.weight[:], existing.weight[:]) > 0 {
			bySport[sport][minute] = current
		}
	}

	var workouts []Workout
	for _, sport := range slices.Sorted(maps.Keys(bySport)) {
		var run []segment
		var runEnd float64
		for _, minute := range slices.Sorted(maps.Keys(bySport[sport])) {
			next := bySport[sport][minute]
			if len(run) > 0 && next.startMs-runEnd > float64(15*time.Minute.Milliseconds()) {
				workouts = append(workouts, stitch(sport, run, runEnd, zone))
				run, runEnd = nil, 0
			}
			run = append(run, next)
			runEnd = max(runEnd, next.endMs)
		}
		workouts = append(workouts, stitch(sport, run, runEnd, zone))
	}

	workouts = slices.DeleteFunc(workouts, func(w Workout) bool { return w.DurationMin < minMinutes })
	slices.SortStableFunc(workouts, func(a, b Workout) int { return cmp.Compare(a.StartMs, b.StartMs) })

	return workouts
}

func stitch(sport int64, run []segment, endMs float64, zone *time.Location) Workout {
	var minutes, steps, meters int64
	var kcal float64
	for _, s := range run {
		duration, _ := toInt(s.basic["duration"])
		count, _ := toInt(s.basic["steps"])
		distance, _ := toInt(s.basic["distance"])
		calories, _ := toFloat(s.basic["calorie"])
		minutes, steps, meters, kcal = minutes+duration, steps+count, meters+distance, kcal+calories/1000
	}

	start, end := int64(run[0].startMs), int64(endMs)
	workout := Workout{
		ID:          strconv.FormatInt(sport, 10) + ":" + strconv.FormatInt(start, 10),
		Source:      Detected,
		SportType:   sport,
		Sport:       sportName(sport),
		StartMs:     start,
		EndMs:       end,
		StartISO:    mustISO(start, zone),
		EndISO:      mustISO(end, zone),
		DurationMin: minutes,
		DurationSec: minutes * 60,
		Segments:    int64(len(run)),
		Device:      textPtr(run[0].record["deviceCode"]),
		Raw:         run[0].record,
	}
	if meters > 0 {
		workout.DistanceKm = new(round(float64(meters)/1000, 2))
	}
	if steps > 0 {
		workout.Steps = &steps
	}
	if kcal > 0 {
		workout.Kcal = new(round(kcal, 1))
	}

	return workout
}

// Window is a time range in epoch milliseconds.
type Window struct{ StartMs, EndMs int64 }

// WithoutOverlap drops detected workouts within five minutes of a recorded one,
// because the watch detects the workouts the user records too.
func WithoutOverlap(detected []Workout, recorded []Window) []Workout {
	pad := 5 * time.Minute.Milliseconds()

	return slices.DeleteFunc(detected, func(w Workout) bool {
		return slices.ContainsFunc(recorded, func(r Window) bool {
			return w.StartMs <= r.EndMs+pad && w.EndMs >= r.StartMs-pad
		})
	})
}
