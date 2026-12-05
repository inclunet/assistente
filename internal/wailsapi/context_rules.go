package wailsapi

import (
	"context"
	"errors"

	"assistente/internal/commandsecurity"
	"assistente/internal/contextrules"
	"assistente/internal/database"
)

type contextRuleAccess struct {
	catalog   contextrules.Catalog
	directory func() string
	capture   func(context.Context) (commandsecurity.Admission, error)
}

func AttachContextRules(s *Settings, catalog contextrules.Catalog, directory func() string, capture func(context.Context) (commandsecurity.Admission, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rules = &contextRuleAccess{catalog: catalog, directory: directory, capture: capture}
}

type ContextRuleList struct {
	Partial bool                   `json:"partial"`
	Project string                 `json:"project"`
	Rules   []database.ContextRule `json:"rules"`
}

func withRules[T any](s *Settings, fn func(context.Context, *contextRuleAccess, string, commandsecurity.Admission) (T, error)) (T, error) {
	s.mu.RLock()
	session, access := s.session, s.rules
	s.mu.RUnlock()
	if access == nil {
		var zero T
		return zero, ErrSettingsNotWired
	}
	return WithUser(session, func(ctx context.Context) (T, error) {
		var zero T
		admit, err := access.capture(ctx)
		if err != nil {
			return zero, err
		}
		directory := access.directory()
		value, err := fn(ctx, access, directory, admit)
		if err != nil {
			return zero, err
		}
		if err := admit.Check(); err != nil {
			return zero, err
		}
		return value, nil
	})
}

func (s *Settings) ListContextRules() (ContextRuleList, error) {
	return withRules(s, func(ctx context.Context, a *contextRuleAccess, dir string, _ commandsecurity.Admission) (ContextRuleList, error) {
		rules, err := a.catalog.List(ctx, dir)
		if rules == nil && err != nil {
			return ContextRuleList{}, err
		}
		return ContextRuleList{Project: dir, Rules: rules, Partial: err != nil}, nil
	})
}

func (s *Settings) SaveContextRule(project string, rule database.ContextRule) error {
	_, err := withRules(s, func(ctx context.Context, a *contextRuleAccess, dir string, admit commandsecurity.Admission) (bool, error) {
		if project != dir {
			return false, errors.New("projeto alterado")
		}
		return true, a.catalog.Save(ctx, dir, rule, admit)
	})
	return err
}

func (s *Settings) DeleteContextRule(project, id string) error {
	_, err := withRules(s, func(ctx context.Context, a *contextRuleAccess, dir string, admit commandsecurity.Admission) (bool, error) {
		if project != dir {
			return false, errors.New("projeto alterado")
		}
		return true, a.catalog.Delete(ctx, dir, id, admit)
	})
	return err
}

func (s *Settings) SetContextRuleActive(project, id, digest string, active bool) error {
	_, err := withRules(s, func(ctx context.Context, a *contextRuleAccess, dir string, admit commandsecurity.Admission) (bool, error) {
		if project != dir {
			return false, errors.New("projeto alterado")
		}
		return true, a.catalog.SetActive(ctx, dir, id, digest, active, admit)
	})
	return err
}
