package service

import (
	"errors"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
)

var ErrConfigHistoryNotFound = errors.New("config history entry not found")

type ConfigService interface {
	GetAll() ([]model.SystemConfig, error)
	BatchUpdate(configs []model.SystemConfig, updatedBy uint64) error
	// ListHistory returns recent config changes (newest first).
	ListHistory(limit int) ([]model.SystemConfigHistory, error)
	// Rollback restores one key to the old value of the given history entry and
	// records the rollback itself as a new history entry.
	Rollback(historyID, updatedBy uint64) (*model.SystemConfig, error)
	// WithRuntimeConfig wires the runtime switch cache so a successful update
	// takes effect immediately instead of after the cache TTL.
	WithRuntimeConfig(rc *RuntimeConfig) ConfigService
}

type configService struct {
	repo    repository.ConfigRepo
	runtime *RuntimeConfig
}

func NewConfigService(repo repository.ConfigRepo) ConfigService {
	return &configService{repo: repo}
}

func (s *configService) WithRuntimeConfig(rc *RuntimeConfig) ConfigService {
	s.runtime = rc
	return s
}

func (s *configService) GetAll() ([]model.SystemConfig, error) {
	return s.repo.GetAll()
}

func (s *configService) BatchUpdate(configs []model.SystemConfig, updatedBy uint64) error {
	// Snapshot current values first so every changed key produces a history row
	// (old → new) for the change log and single-key rollback.
	existing, err := s.repo.GetAll()
	if err != nil {
		return err
	}
	cur := make(map[string]string, len(existing))
	for _, e := range existing {
		cur[e.ConfigKey] = e.ConfigValue
	}
	var history []model.SystemConfigHistory
	for i := range configs {
		configs[i].UpdatedBy = &updatedBy
		oldVal, ok := cur[configs[i].ConfigKey]
		if ok && oldVal == configs[i].ConfigValue {
			continue
		}
		if !ok {
			oldVal = ""
		}
		history = append(history, model.SystemConfigHistory{
			ConfigKey: configs[i].ConfigKey,
			OldValue:  oldVal,
			NewValue:  configs[i].ConfigValue,
			UpdatedBy: &updatedBy,
		})
	}
	if err := s.repo.BatchUpdate(configs); err != nil {
		return err
	}
	if len(history) > 0 {
		if err := s.repo.AddHistory(history); err != nil {
			return err
		}
	}
	// Drop the cached switch values so the new setting is live on the next
	// request; otherwise the admin UI would say "已保存" while the old behaviour
	// persisted for up to a minute (#4 is precisely about the UI and the runtime
	// disagreeing).
	if s.runtime != nil {
		s.runtime.Invalidate()
	}
	return nil
}

func (s *configService) ListHistory(limit int) ([]model.SystemConfigHistory, error) {
	return s.repo.ListHistory(limit)
}

// HistoryByID exposes one history row for handlers that must inspect what a
// rollback would restore before letting it run (e.g. the mandatory-2FA toggle).
func (s *configService) HistoryByID(id uint64) (*model.SystemConfigHistory, error) {
	return s.repo.FindHistoryByID(id)
}

func (s *configService) Rollback(historyID, updatedBy uint64) (*model.SystemConfig, error) {
	entry, err := s.repo.FindHistoryByID(historyID)
	if err != nil {
		return nil, ErrConfigHistoryNotFound
	}
	cfg, err := s.repo.GetByKey(entry.ConfigKey)
	if err != nil {
		return nil, ErrConfigHistoryNotFound
	}
	previous := cfg.ConfigValue
	if previous == entry.OldValue {
		return cfg, nil
	}
	cfg.ConfigValue = entry.OldValue
	cfg.UpdatedBy = &updatedBy
	if err := s.repo.BatchUpdate([]model.SystemConfig{*cfg}); err != nil {
		return nil, err
	}
	_ = s.repo.AddHistory([]model.SystemConfigHistory{{
		ConfigKey: cfg.ConfigKey,
		OldValue:  previous,
		NewValue:  entry.OldValue,
		UpdatedBy: &updatedBy,
	}})
	if s.runtime != nil {
		s.runtime.Invalidate()
	}
	return cfg, nil
}
