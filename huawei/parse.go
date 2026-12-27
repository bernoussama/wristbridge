package huawei

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Device struct {
	Code        string
	Name        *string
	ProductType *string
	MAC         *string
	Raw         Record
}

func ParseDevices(payload Record) []Device {
	var items []Record
	for _, key := range []string{"deviceInfos", "bindDevices", "devices", "data"} {
		if _, ok := payload[key].([]any); ok {
			items = objects(payload[key])
			break
		}
	}

	var devices []Device
	for _, item := range items {
		code := firstOf(item, "deviceCode", "deviceId", "productId", "uniqueId")
		if code == nil {
			continue
		}
		devices = append(devices, Device{
			Code:        Text(code),
			Name:        textPtr(firstOf(item, "deviceName", "name", "model")),
			ProductType: textPtr(firstOf(item, "productType", "deviceType", "deviceTypeId")),
			MAC:         textPtr(firstOf(item, "mac", "deviceMac")),
			Raw:         item,
		})
	}

	return devices
}

type DailyActivity struct {
	Date         string
	Steps        *int64
	DistanceM    *int64
	Kcal         *float64
	ActiveMin    *int64
	WalkMin      *int64
	ActiveHours  *int64
	IntensityMin *int64
	StepGoal     *int64
	Floors       *int64
	Raw          Record

	sportType int64
}

// ParseDailyActivity returns one row per day. The aggregate row (sport type 0)
// matches the rings in the Health app, so it wins over the per-sport rows.
func ParseDailyActivity(payload Record, zone *time.Location) []DailyActivity {
	days := map[string]DailyActivity{}
	for _, record := range objects(payload["sportStat"]) {
		date, ok := normalizeDay(record["recordDay"], zone)
		if !ok {
			continue
		}
		basic := object(record["sportBasicInfo"])
		day := DailyActivity{
			Date:         date,
			Steps:        intPtr(basic["steps"]),
			DistanceM:    intPtr(basic["distance"]),
			ActiveMin:    intPtr(basic["duration"]),
			WalkMin:      intPtr(object(record["dimenDailyActivity"])["walkDurations"]),
			ActiveHours:  intPtr(object(record["activeHourBasic"])["countActiveHour"]),
			IntensityMin: intPtr(object(record["exerciseTimeBasic"])["totalMidHighIntensity"]),
			StepGoal:     intPtr(object(record["goalAchieveBasic"])["stepGoalValueStat"]),
			Floors:       cmp.Or(intPtr(basic["floor"]), intPtr(basic["altitude"])),
			Raw:          record,
		}
		if calories, ok := toFloat(basic["calorie"]); ok {
			day.Kcal = new(round(calories/1000, 1))
		}
		day.sportType, _ = toInt(record["sportType"])

		current, seen := days[date]
		if !seen || (day.sportType == 0 && current.sportType != 0) {
			days[date] = day
		}
	}

	return slices.SortedFunc(maps.Values(days), func(a, b DailyActivity) int { return cmp.Compare(a.Date, b.Date) })
}

// DailyHealth holds the measured daily_health columns of one day.
type DailyHealth struct {
	Date    string
	Metrics map[string]any
	Raw     Record
}

// ParseDailyHealth merges the metric families of getHealthStat by day. Huawei
// sends 0 or -1 for "not measured", so only positive values count.
func ParseDailyHealth(payload Record, zone *time.Location) []DailyHealth {
	days := map[string]DailyHealth{}
	for _, family := range healthFamilies {
		for _, record := range objects(payload[family.list]) {
			date, ok := normalizeDay(record["recordDay"], zone)
			values := object(record[family.block])
			if !ok || values == nil {
				continue
			}

			metrics := map[string]any{}
			for _, m := range family.metrics {
				for _, wire := range m.wire {
					if value, ok := toFloat(values[wire]); ok && value > 0 {
						metrics[m.column] = round(value, 1)
						break
					}
				}
			}
			for _, m := range family.times {
				if ms, ok := toFloat(values[m.wire[0]]); ok {
					if at := localISO(ms, zone); at != nil {
						metrics[m.column] = *at
					}
				}
			}
			if len(metrics) == 0 {
				continue
			}

			day, seen := days[date]
			if !seen {
				day = DailyHealth{Date: date, Metrics: map[string]any{}, Raw: Record{}}
				days[date] = day
			}
			maps.Copy(day.Metrics, metrics)
			day.Raw[family.list] = record
		}
	}

	return slices.SortedFunc(maps.Values(days), func(a, b DailyHealth) int { return cmp.Compare(a.Date, b.Date) })
}

type BodySegment struct {
	FatKg    *float64 `json:"fat_kg,omitempty"`
	MuscleKg *float64 `json:"muscle_kg,omitempty"`
}

type BodyProfile struct {
	HeightCm *int64  `json:"height_cm"`
	Age      *int64  `json:"age"`
	Gender   *string `json:"gender"`
}

type BodyMeasurement struct {
	ID           string
	AtMs         int64
	AtISO        string
	Values       map[string]float64
	Profile      BodyProfile
	Segments     map[string]BodySegment
	FullAnalysis bool
	Unassigned   bool
	Raw          Record
}

// ParseBody reads smart-scale weigh-ins. A scale that reports twice within five
// minutes for the same person counts once, keeping the more complete report.
func ParseBody(records []Record, zone *time.Location) []BodyMeasurement {
	var all []BodyMeasurement
	for _, record := range records {
		for _, sample := range objects(record["samplePoints"]) {
			if sample["key"] != "WEIGHT_BODYFAT_BROAD" {
				continue
			}
			value := sampleObject(sample["value"])
			weight, _ := toFloat(value["bodyWeight"])
			ms, _ := toFloat(cmpAny(sample["startTime"], record["startTime"]))
			if weight <= 0 || ms <= 0 {
				continue
			}
			all = append(all, parseBodyMeasurement(value, int64(ms), zone, sample))
		}
	}
	slices.SortStableFunc(all, func(a, b BodyMeasurement) int { return cmp.Compare(a.AtMs, b.AtMs) })

	var kept []BodyMeasurement
	for _, item := range all {
		if len(kept) > 0 {
			last := &kept[len(kept)-1]
			samePerson := last.Values["weight_kg"] == item.Values["weight_kg"] && last.Profile.equal(item.Profile)
			if samePerson && item.AtMs-last.AtMs <= 5*time.Minute.Milliseconds() {
				if item.completeness() > last.completeness() {
					*last = item
				}
				continue
			}
		}
		kept = append(kept, item)
	}

	return kept
}

func (p BodyProfile) equal(other BodyProfile) bool {
	return equalPtr(p.HeightCm, other.HeightCm) && equalPtr(p.Age, other.Age) && equalPtr(p.Gender, other.Gender)
}

func equalPtr[T comparable](a, b *T) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

func (m BodyMeasurement) completeness() int {
	return len(m.Values) + min(1, len(m.Segments))
}

func parseBodyMeasurement(value Record, ms int64, zone *time.Location, sample Record) BodyMeasurement {
	conflict, _ := toInt(value["conflictFlag"])
	item := BodyMeasurement{
		AtMs:       ms,
		Values:     map[string]float64{},
		Segments:   map[string]BodySegment{},
		Unassigned: conflict == 3 || firstOf(value, "height") == nil,
		Raw:        sample,
	}
	if at := localISO(float64(ms), zone); at != nil {
		item.AtISO = *at
	}
	for _, field := range bodyFields {
		if number := roundPositive(value[field.wire], field.decimals); number != nil {
			item.Values[field.column] = *number
		}
	}

	weight := item.Values["weight_kg"]
	if fat, ok := item.Values["fat_mass_kg"]; ok {
		item.Values["fat_free_mass_kg"] = round(weight-fat, 2)
	}
	if protein, ok := item.Values["protein_kg"]; ok && weight > 0 {
		item.Values["protein_pct"] = round(100*protein/weight, 1)
	}

	height := roundPositive(value["height"], 0)
	if height != nil {
		item.Profile.HeightCm = new(int64(*height))
	}
	if age := roundPositive(value["age"], 0); age != nil {
		item.Profile.Age = new(int64(*age))
	}
	switch gender, _ := toInt(value["gender"]); gender {
	case 1:
		item.Profile.Gender = new("male")
	case 2:
		item.Profile.Gender = new("female")
	}

	pole, _ := toInt(value["pole"])
	_, hasFat := item.Values["body_fat_pct"]
	item.FullAnalysis = pole == 2 && hasFat

	for name, prefix := range bodySegments {
		segment := BodySegment{
			FatKg:    roundPositive(value[prefix+"FatMass"], 2),
			MuscleKg: roundPositive(value[prefix+"MuscleMass"], 2),
		}
		if segment.FatKg != nil || segment.MuscleKg != nil {
			item.Segments[name] = segment
		}
	}

	var heightCm int64
	if item.Profile.HeightCm != nil {
		heightCm = *item.Profile.HeightCm
	}
	item.ID = fmt.Sprintf("%d:%s:%d", ms, strconv.FormatFloat(weight, 'f', -1, 64), heightCm)

	return item
}

func roundPositive(value any, decimals int) *float64 {
	if number, ok := toFloat(value); ok && number > 0 {
		return new(round(number, decimals))
	}

	return nil
}

// cmpAny returns the first value that is present and not zero.
func cmpAny(values ...any) any {
	for _, value := range values {
		if text := Text(value); text != "<nil>" && text != "0" && text != "" {
			return value
		}
	}

	return nil
}

// sampleObject reads a sample value that is an object, or a string holding one.
func sampleObject(value any) Record {
	if text, ok := value.(string); ok {
		parsed, err := decode([]byte(text))
		if err != nil {
			return nil
		}
		value = parsed
	}

	return object(value)
}

// rows collects the records of a versioned page. deleteInfos are left out on purpose:
// they list records that Huawei merged, not data that is gone.
func rows(payload Record) []Record {
	var out []Record
	for _, key := range []string{"detailInfos", "data"} {
		switch group := payload[key].(type) {
		case []any:
			out = append(out, objects(group)...)
		case Record:
			for _, name := range slices.Sorted(maps.Keys(group)) {
				if single := object(group[name]); single != nil && key == "data" {
					out = append(out, single)
				}
				out = append(out, objects(group[name])...)
			}
		}
	}

	return out
}

// Point is one sample of a series.
type Point struct {
	Key       string // Stable across syncs, so writing a point twice keeps one row.
	Series    Series
	SampleKey *string
	StartMs   *int64
	EndMs     *int64
	StartISO  *string
	EndISO    *string
	Device    *string
	Value     *float64
	Text      *string
	Unit      *string
	Raw       Record
}

// ParsePoints flattens versioned records into points.
func ParsePoints(records []Record, series Series, zone *time.Location) []Point {
	var points []Point
	for _, record := range records {
		base := Point{
			Series:  series,
			StartMs: intPtr(record["startTime"]),
			EndMs:   intPtr(record["endTime"]),
			Device:  textPtr(record["deviceCode"]),
		}
		samples, _ := record["samplePoints"].([]any)
		if len(samples) == 0 {
			points = append(points, recordPoint(base, record).finish(record, zone))
			continue
		}
		for _, sample := range objects(samples) {
			points = append(points, samplePoint(base, sample).finish(record, zone))
		}
	}

	return points
}

func samplePoint(point Point, sample Record) Point {
	point.SampleKey = textPtr(sample["key"])
	if start, _ := toInt(sample["startTime"]); start != 0 {
		point.StartMs = &start
	}
	if end, _ := toInt(sample["endTime"]); end != 0 {
		point.EndMs = &end
	}
	point.Raw = sample

	extract, known := extractors[point.Series.ID]
	if value, ok := toFloat(sample["value"]); ok {
		point.Value = &value
	} else if sample["value"] != nil {
		point.Text = new(jsonText(sample["value"]))
		if known {
			if value, ok := toFloat(sampleObject(sample["value"])[extract.field]); ok {
				point.Value = new(round(value*extract.scale, 3))
			}
		}
	}

	switch unit := textPtr(sample["unit"]); {
	case unit != nil && *unit != "0":
		point.Unit = unit
	case point.Series.ID == 7:
		point.Unit = new("bpm")
	case extract.unit != "":
		point.Unit = &extract.unit
	}

	return point
}

func recordPoint(point Point, record Record) Point {
	point.SampleKey = textPtr(record["subType"])
	if point.SampleKey == nil {
		point.SampleKey = &point.Series.Name
	}
	point.Raw = record
	if value, ok := toFloat(record["value"]); ok {
		point.Value = &value
	}

	if point.Series.ID == SportSegments {
		if sport, ok := toInt(record["sportType"]); ok {
			point.SampleKey = new(cmp.Or(sports[sport], strconv.FormatInt(sport, 10)))
		}
		if infos := objects(record["sportBasicInfos"]); len(infos) > 0 {
			if steps, ok := toFloat(infos[0]["steps"]); ok {
				point.Value, point.Unit = &steps, new("steps")
			}
		}
	}
	if point.Value == nil {
		for _, key := range []string{"summaryData", "summary"} {
			if summary := record[key]; summary != nil && summary != "" {
				point.Text = new(jsonText(summary))
				break
			}
		}
	}

	return point
}

func (p Point) finish(record Record, zone *time.Location) Point {
	p.StartISO, p.EndISO = localISOInt(p.StartMs, zone), localISOInt(p.EndMs, zone)

	dataID := textPtr(record["dataId"])
	if dataID != nil && *dataID == "0" {
		dataID = nil
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d|%s|%s|%s|%s|%s|%s", p.Series.ID,
		orEmpty(textPtr(record["recordId"])), orEmpty(dataID), orEmpty(p.SampleKey),
		orEmpty(p.StartMs), orEmpty(p.EndMs), orEmpty(p.Device)))
	p.Key = hex.EncodeToString(sum[:])[:32]

	return p
}

func orEmpty[T any](value *T) string {
	if value == nil {
		return ""
	}

	return fmt.Sprint(*value)
}

func jsonText(value any) string {
	if text, ok := value.(string); ok {
		return text
	}

	return JSON(value)
}

// JSON encodes a value that came from JSON, without escaping HTML characters.
func JSON(value any) string {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		panic(err)
	}

	return strings.TrimSuffix(out.String(), "\n")
}
