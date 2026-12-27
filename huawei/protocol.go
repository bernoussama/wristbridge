// Package huawei speaks the Huawei Health app's cloud protocol: it holds the
// wire constants, the HTTP client, and pure parsers for the responses.
package huawei

import "time"

type Region string

type hosts struct{ session, data string }

var regions = map[Region]hosts{
	"dra":  {"https://healthcommon-dra.things.dbankcloud.com", "https://sportdata-dra.things.dbankcloud.com"},
	"dre":  {"https://healthcommon-dre.things.dbankcloud.com", "https://sportdata-dre.things.dbankcloud.com"},
	"drru": {"https://healthcommon-drru.things.dbankcloud.ru", "https://sportdata-drru.things.dbankcloud.ru"},
	"cn":   {"https://healthcommon-drcn.things.dbankcloud.com", "https://healthdata.dbankcloud.cn"},
}

var siteRegions = map[int64]Region{1: "cn", 5: "dra", 7: "dre", 8: "drru"}

const (
	appVersion = "and_health_17.0.10.300"
	appID      = "com.huawei.health"
	hmsAppID   = "10414141"
	tokenType  = 2
	userAgent  = "Mozilla/5.0 (Linux; Android 12) wristbridge/0.1"

	authorizeURL = "https://oauth-login.cloud.huawei.com/oauth2/v3/authorize"
	hmsVersion   = "HwID_6.12.0.303"
	// RedirectURI is where Huawei sends the browser after sign-in. Only an app can catch it.
	RedirectURI = "hms://redirect_url"

	obtainPath  = "/commonAbility/userAccessToken/obtain"
	refreshPath = "/commonAbility/userAccessToken/refresh"
	queryPath   = "/commonAbility/userAccessToken/query"

	// HomeRegion is where a new account signs in. Its site then decides where its data lives.
	HomeRegion Region = "dra"

	pathSportsStat       = "/dataQuery/sport/v2/getSportsStat"
	pathSportsDetail     = "/dataQuery/sport/getSportsDataByTime"
	pathHealthStat       = "/dataQuery/health/getHealthStat"
	pathHealthData       = "/dataQuery/health/getHealthData"
	pathSyncVersions     = "/dataQuery/common/getSyncVersions"
	pathHealthByVersion  = "/dataQuery/health/getHealthDataByVersion"
	pathSequenceVersion  = "/dataQuery/sequence/getSampleSequenceByVersion"
	pathSportsByVersion  = "/dataQuery/sport/getSportsDataByVersion"
	pathMotionPathByVers = "/dataQuery/path/getMotionPathByVersion"
	pathBindDevices      = "/profile/device/getBindDevice"

	refreshTokenTTL = 180 * 24 * time.Hour
	tokenSlack      = 2 * time.Minute

	windowDays        = 7
	syncVersionsBatch = 25

	typeWeight = 8
	// SportSegments is the sync key of the per-minute sport segments, which have their own endpoint.
	SportSegments     = 1
	SportSegmentsName = "SPORT_SEGMENTS"

	codeBadHUID = 20010004
)

var signInScopes = []string{
	"openid",
	"https://www.huawei.com/auth/account/base.profile",
	"https://www.huawei.com/healthkit/sleep.both",
	"https://www.huawei.com/healthkit/activityrecord.both",
	"https://www.huawei.com/healthkit/activity.both",
}

var (
	authFailedCodes = []int64{1002, 1004}
	fatalCodes      = []int64{20020003, 20020001, codeBadHUID, 1002, 1004, 1005}
	healthStatTypes = []int{3, 7, 9, 11, 12, 16}
	// Hills (2), all-day walking (5), and sleep segments (6-8) aren't workouts.
	sessionSports = []int64{1, 3, 4, 9, 10, 14}
)

// Category picks the endpoint that serves a series.
type Category int

const (
	Points    Category = 0 // getHealthDataByVersion
	Sequences Category = 1 // getSampleSequenceByVersion
)

// Series is one kind of versioned data in the Huawei cloud.
type Series struct {
	ID       int64
	Name     string
	Category Category
}

var AllSeries = []Series{
	{3, "BASIC_SLEEP", Points},
	{4, "BLOOD_GLUCOSE", Points},
	{7, "HEART_RATE", Points},
	{8, "WEIGHT_BODYFAT", Points},
	{9, "PROFESSIONAL_SLEEP", Points},
	{11, "STRESS", Points},
	{15, "LEGACY_ECG", Points},
	{16, "BLOOD_OXYGEN_SATURATION", Points},
	{18, "BODY_THERMOMETER", Points},
	{19, "BLOOD_OXYGEN_REMIND", Points},
	{21, "URIC_ACID", Points},
	{10002, "BLOOD_PRESSURE", Points},
	{200003, "ALTITUDE", Points},
	{200004, "DRINK_WATER", Points},
	{200005, "ACTIVE_HOUR", Points},
	{300002, "SPORT_GOAL_ACHIEVEMENT", Points},
	{300014, "MICRO_WORKOUT", Points},
	{400011, "BODY_TEMPERATURE", Points},
	{400012, "SKIN_TEMPERATURE", Points},
	{400028, "VO2MAX", Points},
	{500001, "BREATH_TRAIN", Points},
	{500002, "OBSTRUCTIVE_SLEEP_APNEA", Points},
	{500007, "ARRHYTHMIA_RESULT", Points},
	{500010, "SLEEP_ON_OFF_BED", Points},
	{500018, "BASAL_METABOLISM", Points},
	{500030, "BREATH_RATE", Points},
	{500031, "EMOTION", Points},
	{500044, "HEART_RATE_VARIABILITY", Points},
	{500048, "WRIST_TEMPERATURE_ALL_NIGHT", Points},
	{500051, "AFIB_BURDEN_RESULT", Points},
	{500052, "RELAXATION", Points},
	{500068, "SLEEP_PRESSURE", Points},
	{30001, "EXTENDED_WORKOUTS", Sequences},
	{34001, "ONE_SECOND_SPORT_DATA", Sequences},
	{700001, "ENVIRONMENTAL_NOISE", Sequences},
	{700002, "PPG_VASCULAR_HEALTH", Sequences},
	{700003, "ECG_VASCULAR_HEALTH", Sequences},
	{700004, "ARRHYTHMIA_PPG", Sequences},
	{700011, "MINDFULNESS", Sequences},
	{700021, "RRI", Sequences},
}

var sports = map[int64]string{
	1: "stairs", 2: "hill", 3: "cycling", 4: "running", 5: "walking", 6: "deep_sleep",
	7: "light_sleep", 8: "awake", 9: "swimming", 10: "other", 14: "unknown", 101: "indoor_running",
	257: "outdoor_walking", 258: "outdoor_running", 259: "outdoor_cycling", 260: "hiking",
	261: "trail_running", 262: "pool_swimming", 263: "open_water_swimming", 264: "treadmill",
	265: "indoor_cycling", 266: "elliptical", 267: "rowing", 279: "strength_training",
	280: "free_training", 281: "indoor_walking", 282: "hiit", 283: "rope_jumping", 284: "yoga",
}

// extractor finds the number inside a sample whose value is a JSON object.
type extractor struct {
	field string
	scale float64
	unit  string
}

var extractors = map[int64]extractor{
	11:     {"score", 1, "score"},
	16:     {"avgSaturation", 1, "%"},
	200003: {"altitude", 1, "m"},
	200005: {"isActive", 1, ""},
	400028: {"vo2Max", 1, "ml/kg/min"},
	500002: {"osaLevel", 1, ""},
	500007: {"ppgIrregularHeartbeat", 1, ""},
	500018: {"basalMetabolism", 0.001, "kcal"},
	500031: {"emotionStatus", 1, ""},
	500044: {"heartRateVariabilityRMSSD", 1, "ms"},
}

// metric maps a daily_health column to the wire fields that may hold it, best first.
type metric struct {
	column string
	wire   []string
}

type healthFamily struct {
	list, block string
	metrics     []metric
	times       []metric
}

var healthFamilies = []healthFamily{
	{list: "heartRateTotal", block: "heartRateBasic", metrics: []metric{
		{"hr_resting", []string{"lastRestHeartRate"}},
		{"hr_resting_avg", []string{"avgRestingHeartRate"}},
		{"hr_min", []string{"minHeartRate"}},
		{"hr_max", []string{"maxHeartRate"}},
		{"hr_last", []string{"lastHeartRate"}},
	}},
	{list: "professionalSleepTotal", block: "professionalSleep", metrics: []metric{
		{"sleep_total_min", []string{"allSleepTime"}},
		{"sleep_deep_min", []string{"deepSleepTime", "dayDeepDurationN3"}},
		{"sleep_light_min", []string{"lightSleepTime", "dayShallowDurationN1N2"}},
		{"sleep_rem_min", []string{"dreamTime", "dayDreamDurationREM"}},
		{"sleep_awake_min", []string{"awakeTime"}},
		{"sleep_nap_min", []string{"daySleepTime"}},
		{"sleep_score", []string{"sleepScore"}},
		{"sleep_efficiency_pct", []string{"sleepEfficiency"}},
		{"sleep_latency_min", []string{"sleepLatency", "newSleepLatency"}},
		{"sleep_wake_ups", []string{"wakeupCnt"}},
		{"sleep_hr_avg", []string{"lastAvgHeartrate"}},
		{"sleep_hrv_ms", []string{"lastAvgHrv"}},
		{"sleep_spo2_pct", []string{"lastAvgSpO2"}},
		{"sleep_breath_rate_avg", []string{"lastAvgBreathrate"}},
	}, times: []metric{
		{"sleep_fell_asleep", []string{"fallAsleepTime"}},
		{"sleep_woke_up", []string{"wakeupTime"}},
		{"sleep_went_to_bed", []string{"goBedTime"}},
		{"sleep_got_out_of_bed", []string{"risingTime"}},
	}},
	{list: "stressTotal", block: "stressBasic", metrics: []metric{
		{"stress_avg", []string{"meanScore"}},
		{"stress_max", []string{"maxScore"}},
		{"stress_min", []string{"minScore"}},
		{"stress_last", []string{"lastScore"}},
		{"stress_measurements", []string{"measureCount"}},
	}},
	{list: "exerciseIntensityTotal", block: "exerciseIntensityBasic", metrics: []metric{
		{"intensity_mod_high_min", []string{"totalMidHighIntensity"}},
	}},
	{list: "bloodOxygenSaturationTotal", block: "bloodOxygenSaturationBasic", metrics: []metric{
		{"spo2_avg", []string{"avgSaturation", "avgBloodOxygen"}},
		{"spo2_min", []string{"minSaturation", "minBloodOxygen"}},
		{"spo2_max", []string{"maxSaturation", "maxBloodOxygen"}},
		{"spo2_last", []string{"lastSaturation", "lastBloodOxygen"}},
	}},
}

// HealthColumns lists every daily_health column the parser can fill.
var HealthColumns = func() (columns []string) {
	for _, family := range healthFamilies {
		for _, m := range append(family.metrics[:len(family.metrics):len(family.metrics)], family.times...) {
			columns = append(columns, m.column)
		}
	}

	return columns
}()

type bodyField struct {
	column, wire string
	decimals     int
}

var bodyFields = []bodyField{
	{"weight_kg", "bodyWeight", 2},
	{"bmi", "bmi", 1},
	{"body_fat_pct", "bodyFatRate", 1},
	{"fat_mass_kg", "bodyFat", 2},
	{"skeletal_muscle_kg", "skeletalMusclelMass", 2}, // The typo is Huawei's.
	{"water_pct", "moistureRate", 1},
	{"water_kg", "moisture", 2},
	{"protein_kg", "proteinRate", 2}, // Kilograms, despite the name.
	{"bone_mass_kg", "boneSalt", 2},
	{"visceral_fat_level", "visceralFatLevel", 1},
	{"bmr_kcal", "basalMetabolism", 0},
	{"body_age", "bodyAge", 0},
	{"body_score", "bodyScore", 0},
	{"waist_hip_ratio", "waistHipRatio", 2},
	{"heart_rate", "heartRate", 0},
}

// BodyColumns lists every body_measurements column that holds a measured or derived number.
var BodyColumns = func() []string {
	columns := []string{"fat_free_mass_kg", "protein_pct"}
	for _, field := range bodyFields {
		columns = append(columns, field.column)
	}

	return columns
}()

var bodySegments = map[string]string{
	"right_arm": "rightArm", "left_arm": "leftArm", "trunk": "trunk",
	"right_leg": "rightLeg", "left_leg": "leftLeg",
}
