package huawei

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Record is one loosely typed JSON object from Huawei. Numbers stay json.Number
// so 64-bit ids survive.
type Record = map[string]any

func decode(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)

	return value, err
}

func object(value any) Record {
	record, _ := value.(Record)

	return record
}

// objects returns the JSON objects in a list, dropping anything else.
func objects(value any) []Record {
	list, _ := value.([]any)
	records := make([]Record, 0, len(list))
	for _, item := range list {
		if record := object(item); record != nil {
			records = append(records, record)
		}
	}

	return records
}

func toFloat(value any) (float64, bool) {
	var text string
	switch v := value.(type) {
	case json.Number:
		text = v.String()
	case string:
		text = strings.TrimSpace(v)
	default:
		return 0, false
	}
	number, err := strconv.ParseFloat(text, 64)

	return number, err == nil
}

func toInt(value any) (int64, bool) {
	number, ok := toFloat(value)

	return int64(number), ok
}

func intPtr(value any) *int64 {
	if number, ok := toInt(value); ok {
		return &number
	}

	return nil
}

func positiveInt(value any) *int64 {
	if number := intPtr(value); number != nil && *number > 0 {
		return number
	}

	return nil
}

// Text formats a JSON scalar as Huawei sent it.
func Text(value any) string {
	return fmt.Sprint(value)
}

func textPtr(value any) *string {
	if value == nil {
		return nil
	}

	return new(Text(value))
}

// firstOf returns the first value that is present and not empty or zero.
func firstOf(record Record, keys ...string) any {
	for _, key := range keys {
		switch value := record[key]; Text(value) {
		case "<nil>", "", "0", "false":
		default:
			return value
		}
	}

	return nil
}

// round rounds to the given number of decimals on the exact binary value, with ties to even.
func round(value float64, decimals int) float64 {
	rounded, _ := strconv.ParseFloat(strconv.FormatFloat(value, 'f', decimals, 64), 64)

	return rounded
}

// localISO formats epoch milliseconds in zone, or returns nil when they aren't a real time.
func localISO(ms float64, zone *time.Location) *string {
	if ms < 1e11 {
		return nil
	}
	at := time.UnixMicro(int64(round(ms*1000, 0))).In(zone)
	layout := "2006-01-02T15:04:05-07:00"
	if at.Nanosecond() != 0 {
		layout = "2006-01-02T15:04:05.000000-07:00"
	}

	return new(at.Format(layout))
}

func localISOInt(ms *int64, zone *time.Location) *string {
	if ms == nil {
		return nil
	}

	return localISO(float64(*ms), zone)
}

// normalizeDay reads a YYYYMMDD number, a dashed date, or an epoch in s, ms, or ns.
func normalizeDay(value any, zone *time.Location) (string, bool) {
	if text, ok := value.(string); ok && strings.Contains(text, "-") {
		digits := strings.ReplaceAll(text, "-", "")

		return parseDay(digits[:min(8, len(digits))])
	}
	number, ok := toFloat(value)
	if !ok {
		return "", false
	}
	digits := strconv.FormatInt(int64(number), 10)
	scale := map[int]float64{10: 1, 13: 1e3, 19: 1e9}[len(digits)]
	switch {
	case len(digits) == 8:
		return parseDay(digits)
	case scale > 0:
		return time.UnixMilli(int64(number / scale * 1000)).In(zone).Format(time.DateOnly), true
	}

	return "", false
}

func parseDay(digits string) (string, bool) {
	day, err := time.Parse("20060102", digits)

	return day.Format(time.DateOnly), err == nil
}
