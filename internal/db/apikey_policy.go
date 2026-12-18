package db

import (
	"context"
	"database/sql"
	"fmt"
)

// APIKeyPolicyPatch carries validated settings from the dashboard. Nil
// fields keep their current database values even during concurrent edits.
type APIKeyPolicyPatch struct {
	RPM, TPM, RPH, RPD, Concurrency   *int
	TokenQuota, QueueTimeout, Context *int
	LimitMicros, LimitTokens          *int64
	BudgetPeriod                      *string
	AlertPct, HardCutoff              *int
	Metadata, Name, PlanID            *string
	Node                              NodeKeyPatch
	Models                            *[]string
	ExactRestriction                  *bool
}

func (r *Repo) UpdateAPIKeyPolicy(ctx context.Context, id string, p APIKeyPolicyPatch) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE apiKeys SET
		rateLimitRPM = COALESCE(?, rateLimitRPM), rateLimitTPM = COALESCE(?, rateLimitTPM),
		rateLimitRPH = COALESCE(?, rateLimitRPH), rateLimitRPD = COALESCE(?, rateLimitRPD),
		rateLimitConcurrency = COALESCE(?, rateLimitConcurrency),
		tokenQuota = COALESCE(?, tokenQuota), queueTimeoutMs = COALESCE(?, queueTimeoutMs),
		contextLimit = COALESCE(?, contextLimit), limitMicros = COALESCE(?, limitMicros),
		limitTokens = COALESCE(?, limitTokens), budgetPeriod = COALESCE(?, budgetPeriod),
		alertPct = COALESCE(?, alertPct), hardCutoff = COALESCE(?, hardCutoff),
		metadata = COALESCE(?, metadata), name = COALESCE(?, name), planId = COALESCE(?, planId)
		WHERE id = ?`, p.RPM, p.TPM, p.RPH, p.RPD, p.Concurrency, p.TokenQuota, p.QueueTimeout,
		p.Context, p.LimitMicros, p.LimitTokens, p.BudgetPeriod, p.AlertPct, p.HardCutoff, p.Metadata, p.Name, p.PlanID, id)
	if err != nil {
		return fmt.Errorf("update key policy: %w", err)
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return sql.ErrNoRows
	}
	if err := writeNodeKeyPatch(ctx, tx, id, p.Node); err != nil {
		return err
	}
	if p.Models != nil {
		engine := engineOf(r.db)
		if p.ExactRestriction != nil && engine != EnginePostgres {
			err = writeExactKeyModelAccess(tx, id, *p.ExactRestriction, *p.Models)
		} else {
			entries := *p.Models
			if p.ExactRestriction != nil && *p.ExactRestriction && len(entries) == 0 {
				entries = []string{SentinelDenyAll}
			}
			err = writeAllowedModels(tx, engine, id, entries)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
