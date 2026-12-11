package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Ramdhannp/kancilbase/internal/plugins"
	"github.com/Ramdhannp/kancilbase/internal/records"
)

// pluginRecords adalah plugins.RecordAccess untuk satu request: View memakai auth pemanggil dan rule
// view collection (sama dengan GET /api/collections/{c}/records/{id}); SetFields memakai jalur
// UpdateSystem.
type pluginRecords struct {
	s *Server
	r *http.Request
}

func (p pluginRecords) View(ctx context.Context, collection, id string, fields []string) (map[string]any, error) {
	s := p.s
	if s.Collections == nil || s.Records == nil {
		return nil, plugins.ErrBadCollection
	}
	c, err := s.Collections.Lookup(ctx, collection)
	if err != nil || c.IsSystem {
		return nil, plugins.ErrBadCollection
	}
	for _, f := range fields {
		if _, ok := c.Field(f); !ok {
			return nil, plugins.ErrBadCollection
		}
	}
	where, err := s.readCond(p.r, c, c.Rules.View, "")
	if err != nil {
		if errors.Is(err, records.ErrNotFound) || errors.Is(err, records.ErrForbidden) || errors.Is(err, errUnauthorized) {
			return nil, plugins.ErrRecordNotFound
		}
		return nil, err
	}
	rec, err := s.Records.Get(ctx, c, id, where, records.ViewQuery{Fields: fields}, nil)
	if err != nil {
		if errors.Is(err, records.ErrNotFound) || errors.Is(err, records.ErrForbidden) {
			return nil, plugins.ErrRecordNotFound
		}
		return nil, err
	}
	return map[string]any(rec), nil
}

func (p pluginRecords) SetFields(ctx context.Context, collection, id string, values map[string]any) error {
	s := p.s
	if s.Collections == nil || s.Records == nil {
		return plugins.ErrBadCollection
	}
	c, err := s.Collections.Lookup(ctx, collection)
	if err != nil || c.IsSystem {
		return plugins.ErrBadCollection
	}
	if _, err := s.Records.UpdateSystem(ctx, c, id, values, nil); err != nil {
		var fe records.FieldErrors
		switch {
		case errors.Is(err, records.ErrNotFound):
			return plugins.ErrRecordNotFound
		case errors.As(err, &fe):
			return fmt.Errorf("%w: %s", plugins.ErrInvalidValue, fe.Error())
		}
		return err
	}
	return nil
}
