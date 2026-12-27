package health

import (
	"context"
	"slices"
	"strconv"

	"go.laravel.com/db"

	"app/huawei"
)

func upsert(ctx context.Context, table, key string, rows []db.Values) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		for chunk := range slices.Chunk(rows, 500) {
			if _, err := db.Table(table).Upsert(ctx, chunk, []string{key}, nil); err != nil {
				return err
			}
		}

		return nil
	})
}

// add writes the rows whose key is not stored yet.
func add(ctx context.Context, table string, rows []db.Values) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		for chunk := range slices.Chunk(rows, 500) {
			if _, err := db.Table(table).InsertOrIgnore(ctx, chunk...); err != nil {
				return err
			}
		}

		return nil
	})
}

// save writes one row per item, replacing the stored one.
func save[T any](ctx context.Context, table, key string, items []T, row func(index int, item T) db.Values) error {
	return upsert(ctx, table, key, stamped(ctx, items, row))
}

// stamped makes one row per item, stamped with the current time.
func stamped[T any](ctx context.Context, items []T, row func(index int, item T) db.Values) []db.Values {
	now := timestamp(ctx)
	rows := make([]db.Values, len(items))
	for i, item := range items {
		rows[i] = row(i, item)
		rows[i]["updated_at"] = now
	}

	return rows
}

func saveDevices(ctx context.Context, devices []huawei.Device) error {
	return save(ctx, "devices", "device_code", devices, func(_ int, d huawei.Device) db.Values {
		return db.Values{
			"device_code": d.Code, "name": d.Name, "product_type": d.ProductType, "mac": d.MAC,
			"raw_json": huawei.JSON(d.Raw),
		}
	})
}

func saveDailyActivity(ctx context.Context, days []huawei.DailyActivity) error {
	return save(ctx, "daily_activity", "date", days, activityRow)
}

func addDailyActivity(ctx context.Context, days []huawei.DailyActivity) error {
	return add(ctx, "daily_activity", stamped(ctx, days, activityRow))
}

func activityRow(_ int, d huawei.DailyActivity) db.Values {
	return db.Values{
		"date": d.Date, "steps": d.Steps, "distance_m": d.DistanceM, "kcal": d.Kcal,
		"active_min": d.ActiveMin, "walk_min": d.WalkMin, "active_hours": d.ActiveHours,
		"intensity_min": d.IntensityMin, "step_goal": d.StepGoal, "floors": d.Floors,
		"raw_json": huawei.JSON(d.Raw),
	}
}

func saveDailyHealth(ctx context.Context, days []huawei.DailyHealth) error {
	return save(ctx, "daily_health", "date", days, healthValues)
}

func addDailyHealth(ctx context.Context, days []huawei.DailyHealth) error {
	return add(ctx, "daily_health", stamped(ctx, days, healthValues))
}

func healthValues(_ int, d huawei.DailyHealth) db.Values {
	row := db.Values{"date": d.Date, "raw_json": huawei.JSON(d.Raw)}
	for _, column := range huawei.HealthColumns {
		row[column] = d.Metrics[column]
	}

	return row
}

func saveWorkouts(ctx context.Context, workouts []huawei.Workout) error {
	return save(ctx, "workouts", "id", workouts, func(_ int, w huawei.Workout) db.Values {
		var splits *string
		if len(w.Splits) > 0 {
			splits = new(huawei.JSON(w.Splits))
		}

		return db.Values{
			"id": w.ID, "source": string(w.Source), "sport_type": w.SportType, "sport": w.Sport,
			"start_ms": w.StartMs, "end_ms": w.EndMs, "start_iso": w.StartISO, "end_iso": w.EndISO,
			"duration_min": w.DurationMin, "duration_sec": w.DurationSec, "distance_km": w.DistanceKm,
			"steps": w.Steps, "kcal": w.Kcal, "avg_hr": w.AvgHR, "max_hr": w.MaxHR,
			"avg_pace_sec_km": w.AvgPaceSecKm, "has_route": w.HasRoute, "splits_json": splits,
			"segments": w.Segments, "device_code": w.Device, "raw_json": huawei.JSON(w.Raw),
		}
	})
}

func savePaths(ctx context.Context, paths []huawei.Record) error {
	return save(ctx, "workout_paths", "id", paths, func(i int, path huawei.Record) db.Values {
		row := db.Values{"id": huawei.PathID(path, i), "raw_json": huawei.JSON(path)}
		for column, wire := range map[string]string{
			"start_ms": "startTime", "end_ms": "endTime", "sport_type": "sportType", "device_code": "deviceCode",
		} {
			row[column] = nil
			if path[wire] != nil {
				row[column] = huawei.Text(path[wire])
			}
		}

		return row
	})
}

func saveBody(ctx context.Context, measurements []huawei.BodyMeasurement) error {
	return save(ctx, "body_measurements", "id", measurements, func(_ int, m huawei.BodyMeasurement) db.Values {
		row := db.Values{
			"id": m.ID, "measured_at_ms": m.AtMs, "measured_at_iso": m.AtISO,
			"height_cm": m.Profile.HeightCm, "full_analysis": m.FullAnalysis, "unassigned": m.Unassigned,
			"segments_json": nil, "profile_json": huawei.JSON(m.Profile), "raw_json": huawei.JSON(m.Raw),
		}
		if len(m.Segments) > 0 {
			row["segments_json"] = huawei.JSON(m.Segments)
		}
		for _, column := range huawei.BodyColumns {
			row[column] = nil
			if value, ok := m.Values[column]; ok {
				row[column] = value
			}
		}

		return row
	})
}

func savePoints(ctx context.Context, points []huawei.Point) error {
	return save(ctx, "health_points", "dedup_key", points, func(_ int, p huawei.Point) db.Values {
		return db.Values{
			"dedup_key": p.Key, "type_id": p.Series.ID, "type_name": p.Series.Name,
			"category": int(p.Series.Category), "sample_key": p.SampleKey, "start_ms": p.StartMs,
			"end_ms": p.EndMs, "start_iso": p.StartISO, "end_iso": p.EndISO, "device_code": p.Device,
			"value_num": p.Value, "value_text": p.Text, "unit": p.Unit, "raw_json": huawei.JSON(p.Raw),
		}
	})
}

func seriesCursor(id int64) string { return "series:" + strconv.FormatInt(id, 10) }

func cursor(ctx context.Context, key string) (version int64, known bool, err error) {
	version, err = db.SelectOne[int64](ctx, "select last_version from sync_cursors where cursor_key = ?", key)
	if db.IsNotFound(err) {
		return 0, false, nil
	}

	return version, err == nil, err
}

func setCursor(ctx context.Context, key string, version int64, target *int64) error {
	return upsert(ctx, "sync_cursors", "cursor_key", []db.Values{{
		"cursor_key": key, "last_version": version, "cloud_target_version": target, "updated_at": timestamp(ctx),
	}})
}
