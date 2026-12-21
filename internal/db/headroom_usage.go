package db

import (
	"context"
	"time"

	"9router/proxy/internal/analyticsrange"
)

// HeadroomUsage summarizes only successful Go gateway requests whose
// Headroom stage actually reduced the outbound body. Counts are estimates:
// the gateway uses the same bytes/4 approximation on both sides.
type HeadroomUsage struct {
	Requests     int64   `json:"requests"`
	BeforeTokens int64   `json:"beforeTokens"`
	AfterTokens  int64   `json:"afterTokens"`
	SavedTokens  int64   `json:"savedTokens"`
	ReductionPct float64 `json:"reductionPct"`
	Estimated    bool    `json:"estimated"`
	Period       string  `json:"period"`
}

func (r *Repo) InsertHeadroomUsage(ctx context.Context, requestID string, before, after int) error {
	if requestID == "" || before <= after || after < 0 {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO headroomUsage (requestId,timestamp,beforeTokens,afterTokens) VALUES (?,?,?,?) ON CONFLICT(requestId) DO NOTHING`, requestID, time.Now().UTC().Format(time.RFC3339), before, after)
	return err
}

func (r *Repo) GetHeadroomUsage(ctx context.Context, win analyticsrange.Window) (HeadroomUsage, error) {
	result := HeadroomUsage{Estimated: true}
	query := `SELECT COUNT(*), COALESCE(SUM(beforeTokens),0), COALESCE(SUM(afterTokens),0) FROM headroomUsage` + windowPredicate(win)
	err := r.db.QueryRowContext(ctx, query, windowArgs(win)...).Scan(&result.Requests, &result.BeforeTokens, &result.AfterTokens)
	if err != nil {
		return result, err
	}
	result.SavedTokens = result.BeforeTokens - result.AfterTokens
	if result.BeforeTokens > 0 {
		result.ReductionPct = float64(result.SavedTokens) * 100 / float64(result.BeforeTokens)
	}
	return result, nil
}
