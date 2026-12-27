package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000002_create_cache_table", Run: createCacheTable},
	{Name: "2026_12_26_000000_create_tokens_table", Run: createTokensTable},
	{Name: "2026_12_26_000001_create_health_tables", Run: createHealthTables},
	{Name: "2026_12_26_000002_create_oauth_tables", Run: createOAuthTables},
	{Name: "2026_12_27_000000_name_indoor_runs", Run: nameIndoorRuns},
	{Name: "2026_12_27_000001_create_sessions_table", Run: createSessionsTable},
}
