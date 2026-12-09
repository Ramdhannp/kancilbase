package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// RuleChangeKind menandai baris _logs yang berisi perubahan rule (sama dengan
// collections.RuleChangeKind). Riwayat permanennya ada di _rule_changes.
const RuleChangeKind = "rule_change"

// maxAuditRule adalah batas panjang kolom before/after di _rule_changes.
const maxAuditRule = 4096

var ruleOps = []string{"list", "view", "create", "update", "delete"}

type ruleSnap struct {
	id, name string
	rules    schema.Rules
}

func ruleOf(r *schema.Rules, op string) *string {
	switch op {
	case "list":
		return r.List
	case "view":
		return r.View
	case "create":
		return r.Create
	case "update":
		return r.Update
	case "delete":
		return r.Delete
	}
	return nil
}

// normRule: spasi di tepi dibuang, string kosong = nil (hanya superuser), sama dengan
// collections.NormalizeRules.
func normRule(p *string) *string {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	if v == "" {
		return nil
	}
	return &v
}

func readRuleSnap(ctx context.Context, tx pgx.Tx, id, name string) *ruleSnap {
	var s ruleSnap
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT id::text, name, rules FROM _collections
		WHERE id::text = $1 OR (name = $2 AND NOT EXISTS (SELECT 1 FROM _collections WHERE id::text = $1)) LIMIT 1`, id, name).Scan(&s.id, &s.name, &raw)
	if errors.Is(err, pgx.ErrNoRows) || err != nil {
		return nil
	}
	_ = json.Unmarshal(raw, &s.rules)
	return &s
}

// applyMetadataAudited menerapkan metadata file migrasi (ApplyMetadata) dan mencatat setiap rule
// yang berubah karenanya di _rule_changes dan _logs, di transaksi file yang sama. Perubahan rule
// lewat file mengubah akses data live seperti perubahan lewat admin UI, jadi riwayat rule tidak
// boleh berlubang; sumbernya ditandai dengan nama file di recorded_in.
func applyMetadataAudited(ctx context.Context, tx pgx.Tx, file string, meta []MetaChange, opts runOptions) error {
	type pending struct {
		m      MetaChange
		before *ruleSnap
	}
	var watch []pending
	for _, m := range meta {
		if (m.Op != OpCreate && m.Op != OpUpdate) || m.After == nil || m.After.Rules == nil {
			continue
		}
		oldName := m.Collection
		if m.Before != nil && m.Before.Name != "" {
			oldName = m.Before.Name
		}
		watch = append(watch, pending{m: m, before: readRuleSnap(ctx, tx, m.ID, oldName)})
	}
	if err := ApplyMetadata(ctx, tx, meta); err != nil {
		return err
	}
	for _, w := range watch {
		name := w.m.After.Name
		if name == "" {
			name = w.m.Collection
		}
		after := readRuleSnap(ctx, tx, w.m.ID, name)
		if after == nil {
			continue
		}
		var before schema.Rules
		if w.before != nil {
			before = w.before.rules
		}
		for _, op := range ruleOps {
			b, a := normRule(ruleOf(&before, op)), normRule(ruleOf(&after.rules, op))
			if (b == nil) == (a == nil) && (b == nil || *b == *a) {
				continue
			}
			if err := logRuleChange(ctx, tx, file, after, op, b, a, opts); err != nil {
				return fmt.Errorf("catat perubahan rule %s.%s: %w", after.name, op, err)
			}
		}
	}
	return nil
}

func clip(p *string) (*string, bool) {
	if p == nil {
		return nil, false
	}
	if r := []rune(*p); len(r) > maxAuditRule {
		s := string(r[:maxAuditRule])
		return &s, true
	}
	return p, false
}

func logRuleChange(ctx context.Context, tx pgx.Tx, file string, c *ruleSnap, op string, before, after *string, opts runOptions) error {
	before, cb := clip(before)
	after, ca := clip(after)
	env := opts.env
	if env != "dev" && env != "production" {
		env = ""
	}
	level := "info"
	if env == "production" {
		level = "warn"
	}
	actor := "migrasi " + file
	reason := "Diterapkan oleh file migrasi " + file
	via := opts.via
	if via == "" {
		via = ViaCLI
	}
	var actorColl, actorID any
	if opts.actor.Collection != "" && opts.actor.ID != "" {
		actorColl, actorID = opts.actor.Collection, opts.actor.ID
	}
	data, _ := json.Marshal(map[string]any{
		"kind": RuleChangeKind, "action": "rule.change", "collectionId": c.id, "collection": c.name, "op": op,
		"before": before, "after": after, "actor": actor, "env": env, "reason": reason,
		"recordedIn": file, "source": "migration", "via": via, "truncated": cb || ca,
	})
	var logID int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO _logs (level, message, collection, actor_collection, actor_id, data)
		 VALUES ($1, $2, $3, $4, $5::uuid, $6) RETURNING id`,
		level, fmt.Sprintf("Rule %s collection %s diubah oleh migrasi %s", op, c.name, file), c.name, actorColl, actorID, data).Scan(&logID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO _rule_changes (collection_id, collection, op, before, after, actor, actor_collection, actor_id,
		                            env, reason, recorded_in, log_id)
		 VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8::uuid, $9, $10, $11, $12)`,
		c.id, c.name, op, before, after, actor, actorColl, actorID, env, reason, file, logID)
	return err
}
