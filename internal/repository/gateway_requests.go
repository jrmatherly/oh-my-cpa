package repository

import (
	"context"
	"fmt"

	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// HasGatewayRequests says whether a kept request came through the Claude apps gateway. It reads one
// entry of the index on the caller.
func (r *Repository) HasGatewayRequests(ctx context.Context) (bool, error) {
	from, to := usage.GatewayCallerRange()
	var has bool
	err := r.ReadSQL().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM usage_events WHERE api_group_key >= ? AND api_group_key < ?)`, from, to).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("look for gateway requests: %w", err)
	}
	return has, nil
}
