package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"9router/proxy/internal/models"
)

// NodeKeyPatch contains the portable key fields. The flag distinguishes a
// request to clear the limit from one that only changes note or expiry.
type NodeKeyPatch struct {
	ExpiresAt     *string
	Note          *string
	SetUsageLimit bool
	UsageLimit    *models.APIKeyUsageLimit
}

func (r *Repo) SetNodeKeyFields(ctx context.Context, id string, patch NodeKeyPatch) error {
	return writeNodeKeyPatch(ctx, r.db, id, patch)
}

func writeNodeKeyPatch(ctx context.Context, writer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, id string, patch NodeKeyPatch) error {
	var sets []string
	var args []any
	if patch.ExpiresAt != nil {
		sets = append(sets, "expiresAt = NULLIF(?, '')")
		args = append(args, *patch.ExpiresAt)
	}
	if patch.Note != nil {
		sets = append(sets, "note = NULLIF(?, '')")
		args = append(args, *patch.Note)
	}
	if patch.SetUsageLimit {
		sets = append(sets, "limitType = ?", "limitValue = ?", "limitReset = ?")
		if patch.UsageLimit == nil {
			args = append(args, nil, nil, nil)
		} else {
			args = append(args, patch.UsageLimit.Type, patch.UsageLimit.Value, patch.UsageLimit.Reset)
		}
	}
	if len(sets) == 0 {
		return nil
	}
	if _, err := writer.ExecContext(ctx, "UPDATE apiKeys SET "+strings.Join(sets, ", ")+" WHERE id = ?", append(args, id)...); err != nil {
		return fmt.Errorf("update portable API key fields: %w", err)
	}
	return nil
}
