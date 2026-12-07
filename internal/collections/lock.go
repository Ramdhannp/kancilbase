package collections

import (
	"strings"

	"github.com/Ramdhannp/kancilbase/internal/filter"
	"github.com/Ramdhannp/kancilbase/internal/schema"
)

// LockedRules adalah rule collection baru: semua kosong, artinya hanya superuser yang bisa
// membaca dan menulis (aman secara default, PRD 2.3). Akses dibuka eksplisit lewat rule.
func LockedRules() schema.Rules { return schema.Rules{} }

// Tingkat kunci collection.
const (
	LockLocked  = "locked"  // semua rule kosong
	LockPartial = "partial" // sebagian operasi masih khusus superuser
	LockOpen    = "open"    // semua operasi punya rule
)

// Lock merangkum status akses collection untuk admin UI.
type Lock struct {
	Level string `json:"level"`
	// Locked: operasi dengan rule kosong (hanya superuser).
	Locked []string `json:"locked"`
	// Public: operasi dengan @public (siapa pun, termasuk anonim).
	Public []string `json:"public"`
	// Broken: rule yang tidak valid lagi terhadap skema (mis. field-nya dihapus). Rule seperti
	// ini selalu menolak akses, jadi efeknya sama dengan terkunci.
	Broken []string `json:"broken"`
}

// LockStatus menghitung status kunci dari rule collection.
func LockStatus(c *schema.Collection, resolve filter.Resolver) Lock {
	l := Lock{Locked: []string{}, Public: []string{}, Broken: []string{}}
	for _, op := range RuleOps {
		rule := RuleFor(c.Rules, op)
		switch {
		case rule == nil || strings.TrimSpace(*rule) == "":
			l.Locked = append(l.Locked, op)
		case strings.TrimSpace(*rule) == "@public":
			l.Public = append(l.Public, op)
		default:
			if resolve != nil && ValidateRules(c, ruleOnly(op, rule), resolve) != nil {
				l.Broken = append(l.Broken, op)
			}
		}
	}
	switch {
	case len(l.Locked) == len(RuleOps):
		l.Level = LockLocked
	case len(l.Locked) == 0:
		l.Level = LockOpen
	default:
		l.Level = LockPartial
	}
	return l
}

func ruleOnly(op string, rule *string) schema.Rules {
	var r schema.Rules
	*ruleOf(&r, op) = rule
	return r
}
