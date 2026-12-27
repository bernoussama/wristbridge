package commands

import (
	"context"

	"go.laravel.com/schedule"
)

func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Command("huawei:sync").EveryThirtyMinutes()
	s.Command("auth:prune-tokens").Daily()
	s.Command("oauth:prune").Daily()
}
