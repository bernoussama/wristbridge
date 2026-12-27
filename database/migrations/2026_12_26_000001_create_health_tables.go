package migrations

import (
	"context"

	"go.laravel.com/db"
)

func createHealthTables(ctx context.Context) error {
	for _, statement := range []string{
		`CREATE TABLE devices (
    device_code TEXT PRIMARY KEY,
    name TEXT,
    product_type TEXT,
    mac TEXT,
    raw_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
)`,
		`CREATE TABLE daily_activity (
    date TEXT PRIMARY KEY,
    steps INTEGER,
    distance_m INTEGER,
    kcal REAL,
    active_min INTEGER,
    walk_min INTEGER,
    active_hours INTEGER,
    intensity_min INTEGER,
    step_goal INTEGER,
    floors INTEGER,
    raw_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
)`,
		`CREATE TABLE daily_health (
    date TEXT PRIMARY KEY,
    hr_resting INTEGER,
    hr_resting_avg INTEGER,
    hr_min INTEGER,
    hr_max INTEGER,
    hr_last INTEGER,
    sleep_total_min INTEGER,
    sleep_deep_min INTEGER,
    sleep_light_min INTEGER,
    sleep_rem_min INTEGER,
    sleep_awake_min INTEGER,
    sleep_nap_min INTEGER,
    sleep_score INTEGER,
    sleep_efficiency_pct REAL,
    sleep_latency_min INTEGER,
    sleep_wake_ups INTEGER,
    sleep_hr_avg REAL,
    sleep_hrv_ms REAL,
    sleep_spo2_pct REAL,
    sleep_breath_rate_avg REAL,
    sleep_fell_asleep TEXT,
    sleep_woke_up TEXT,
    sleep_went_to_bed TEXT,
    sleep_got_out_of_bed TEXT,
    stress_avg REAL,
    stress_min INTEGER,
    stress_max INTEGER,
    stress_last INTEGER,
    stress_measurements INTEGER,
    intensity_mod_high_min INTEGER,
    spo2_avg REAL,
    spo2_min REAL,
    spo2_max REAL,
    spo2_last REAL,
    raw_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
)`,
		`CREATE TABLE workouts (
    id TEXT PRIMARY KEY,
    source TEXT NOT NULL DEFAULT 'detected',
    sport_type INTEGER NOT NULL,
    sport TEXT NOT NULL,
    start_ms INTEGER NOT NULL,
    end_ms INTEGER NOT NULL,
    start_iso TEXT NOT NULL,
    end_iso TEXT NOT NULL,
    duration_min INTEGER NOT NULL,
    duration_sec INTEGER,
    distance_km REAL,
    steps INTEGER,
    kcal REAL,
    avg_hr INTEGER,
    max_hr INTEGER,
    avg_pace_sec_km REAL,
    has_route INTEGER NOT NULL DEFAULT 0,
    splits_json TEXT,
    segments INTEGER NOT NULL,
    device_code TEXT,
    raw_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
)`,
		`CREATE INDEX idx_workouts_start_ms ON workouts(start_ms DESC)`,
		`CREATE TABLE workout_paths (
    id TEXT PRIMARY KEY,
    start_ms INTEGER,
    end_ms INTEGER,
    sport_type INTEGER,
    device_code TEXT,
    raw_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
)`,
		`CREATE TABLE body_measurements (
    id TEXT PRIMARY KEY,
    measured_at_ms INTEGER NOT NULL,
    measured_at_iso TEXT NOT NULL,
    weight_kg REAL,
    bmi REAL,
    body_fat_pct REAL,
    fat_mass_kg REAL,
    fat_free_mass_kg REAL,
    skeletal_muscle_kg REAL,
    water_pct REAL,
    water_kg REAL,
    protein_kg REAL,
    protein_pct REAL,
    bone_mass_kg REAL,
    visceral_fat_level REAL,
    bmr_kcal INTEGER,
    body_age INTEGER,
    body_score INTEGER,
    waist_hip_ratio REAL,
    heart_rate INTEGER,
    height_cm INTEGER,
    full_analysis INTEGER NOT NULL,
    unassigned INTEGER NOT NULL,
    segments_json TEXT,
    profile_json TEXT,
    raw_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
)`,
		`CREATE INDEX idx_body_measured_at ON body_measurements(measured_at_ms DESC)`,
		`CREATE TABLE health_points (
    dedup_key TEXT PRIMARY KEY,
    type_id INTEGER NOT NULL,
    type_name TEXT NOT NULL,
    category INTEGER NOT NULL,
    sample_key TEXT,
    start_ms INTEGER,
    end_ms INTEGER,
    start_iso TEXT,
    end_iso TEXT,
    device_code TEXT,
    value_num REAL,
    value_text TEXT,
    unit TEXT,
    raw_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
)`,
		`CREATE INDEX idx_health_points_type_time ON health_points(type_id, start_ms DESC)`,
		`CREATE TABLE sync_cursors (
    cursor_key TEXT PRIMARY KEY,
    last_version INTEGER NOT NULL,
    cloud_target_version INTEGER,
    updated_at TEXT NOT NULL
)`,
		`CREATE TABLE sync_runs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    started_at TEXT NOT NULL,
    finished_at TEXT,
    status TEXT NOT NULL,
    days INTEGER NOT NULL,
    full_sync INTEGER NOT NULL,
    summary_json TEXT,
    error TEXT
)`,
		`CREATE TABLE huawei_accounts (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    credentials TEXT NOT NULL,
    updated_at TEXT NOT NULL
)`,
	} {
		if _, err := db.Exec(ctx, statement); err != nil {
			return err
		}
	}

	return nil
}
