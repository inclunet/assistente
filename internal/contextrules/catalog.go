package contextrules

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	Personal   = "personal"
	Project    = "project"
	Repository = "repository"
	Plugin     = "plugin"
)

// Catalog uses the immutable installed revision to discover plugin rules on
// demand in the manager. Prompt construction reads only activated definitions.
type Catalog struct {
	DB          func() *gorm.DB
	PluginRules func(context.Context) ([]Rule, error)
}

type ruleQuery int

const (
	turnRules ruleQuery = iota
	projectWideRules
	managementRules
)

func (c Catalog) rules(ctx context.Context, directory string, root *os.Root, queryMode ruleQuery) ([]Rule, error) {
	rules := []Rule{}
	var problem error
	if root != nil {
		rules, problem = ProjectRules(ctx, root)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if queryMode == projectWideRules {
		rules = slices.DeleteFunc(rules, func(r Rule) bool { return len(r.Patterns) > 0 })
		if len(rules) == 0 {
			return nil, problem
		}
	}
	if rules == nil {
		rules = []Rule{}
	}
	for i := range rules {
		rules[i].Origin = Repository
		rules[i].Source = directory
		rules[i].ID = "file:" + rules[i].Name
	}
	if c.DB == nil {
		return rules, problem
	}
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	db := c.DB()
	if db == nil {
		return nil, errors.New("catálogo de regras indisponível")
	}
	var saved []Rule
	query := db.WithContext(ctx).Where("user_id=?", owner)
	if queryMode == projectWideRules {
		query = query.Where("origin=? AND source=?", Repository, directory)
	} else {
		query = query.Where("(origin IN ? OR source=?)", []string{Personal, Plugin}, directory)
	}
	if err := query.Order("origin, source, name").Find(&saved).Error; err != nil {
		return nil, err
	}
	type key struct{ source, name, digest string }
	activated := map[key]bool{}
	disabled := map[string]bool{}
	for _, r := range saved {
		switch r.Origin {
		case Repository:
			disabled[r.Name] = true
		case Plugin:
			if queryMode == managementRules {
				activated[key{r.Source, r.Name, r.Digest}] = true
			} else {
				rules = append(rules, r)
			}
		default:
			rules = append(rules, r)
		}
	}
	for i := range rules {
		if rules[i].Origin == Repository {
			rules[i].Disabled = disabled[rules[i].Name]
		}
	}
	if queryMode == managementRules && c.PluginRules != nil {
		items, err := c.PluginRules(ctx)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		problem = errors.Join(problem, err)
		for _, r := range items {
			r.Disabled = !activated[key{r.Source, r.Name, r.Digest}]
			rules = append(rules, r)
		}
	}
	return rules, problem
}

func (c Catalog) List(ctx context.Context, directory string) ([]Rule, error) {
	var root *os.Root
	if directory != "" {
		if !filepath.IsAbs(directory) {
			return nil, ErrInvalid
		}
		var err error
		root, err = os.OpenRoot(directory)
		if err != nil {
			items, catalogErr := c.rules(ctx, directory, nil, managementRules)
			return items, errors.Join(err, catalogErr)
		}
		defer func() { _ = root.Close() }()
	}
	return c.rules(ctx, directory, root, managementRules)
}

func (c Catalog) change(ctx context.Context, admit commandsecurity.Admission, fn func(*gorm.DB, string) error) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if admit == nil || c.DB == nil {
		return database.ErrUserScopeRequired
	}
	return database.WithSQLiteAdmittedCommit(ctx, c.DB(), "context.rules", func(tx *gorm.DB) error { return fn(tx, owner) }, admit)
}

func (c Catalog) Save(ctx context.Context, directory string, input Rule, admit commandsecurity.Admission) error {
	if input.Origin != Personal && input.Origin != Project {
		return ErrInvalid
	}
	r, err := definition(strings.TrimSpace(input.Name), slices.Clone(input.Patterns), input.Instructions)
	if err != nil {
		return err
	}
	r.Origin = input.Origin
	if r.Origin == Project {
		if !filepath.IsAbs(directory) || directory != input.Source {
			return ErrInvalid
		}
		r.Source = directory
	}
	return c.change(ctx, admit, func(tx *gorm.DB, owner string) error {
		r.UserID = owner
		if input.ID == "" {
			return tx.Create(&r).Error
		}
		var old Rule
		if err := tx.Where("id=? AND user_id=? AND (origin=? OR (origin=? AND source=?))", input.ID, owner, Personal, Project, directory).Take(&old).Error; err != nil {
			return err
		}
		old.Name, old.Patterns, old.Instructions, old.Origin, old.Source = r.Name, r.Patterns, r.Instructions, r.Origin, r.Source
		return tx.Save(&old).Error
	})
}

func (c Catalog) Delete(ctx context.Context, directory, id string, admit commandsecurity.Admission) error {
	return c.change(ctx, admit, func(tx *gorm.DB, owner string) error {
		res := tx.Where("id=? AND user_id=? AND (origin=? OR (origin=? AND source=?))", id, owner, Personal, Project, directory).Delete(&Rule{})
		if res.Error == nil && res.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return res.Error
	})
}

// PluginRuleID ties a displayed decision to its installation lifecycle, including disable and re-enable.
func PluginRuleID(installationID, entry string, generation uint64) string {
	return "plugin:" + installationID + ":" + strconv.FormatUint(generation, 10) + ":" + entry
}

func (c Catalog) SetActive(ctx context.Context, directory, id, digest string, active bool, admit commandsecurity.Admission) error {
	if !strings.HasPrefix(id, "file:") && !strings.HasPrefix(id, "plugin:") {
		return c.change(ctx, admit, func(tx *gorm.DB, owner string) error {
			res := tx.Model(&Rule{}).Where("user_id=? AND id=? AND (origin=? OR (origin=? AND source=?))", owner, id, Personal, Project, directory).Update("disabled", !active)
			if res.Error == nil && res.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
			return res.Error
		})
	}
	items, err := c.List(ctx, directory)
	if err != nil && items == nil {
		return err
	}
	for _, r := range items {
		if r.ID != id || r.Digest != digest {
			continue
		}
		return c.change(ctx, admit, func(tx *gorm.DB, owner string) error {
			if r.Origin == Plugin {
				var row database.PluginInstallation
				if err := tx.Where("user_id=? AND id=? AND digest=? AND disabled=?", owner, r.Source, digest, false).Take(&row).Error; err != nil {
					return err
				}
				if id != PluginRuleID(row.ID, r.Name, row.HookGeneration) {
					return gorm.ErrRecordNotFound
				}
			}
			filter := tx.Where("user_id=? AND origin=? AND source=? AND name=?", owner, r.Origin, r.Source, r.Name)
			if r.Origin == Plugin && !active || r.Origin == Repository && active {
				return filter.Delete(&Rule{}).Error
			}
			r.ID = ""
			r.UserID = owner
			r.Disabled = r.Origin == Repository
			if r.Disabled {
				r.Instructions = ""
				r.Patterns = nil
			}
			return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&r).Error
		})
	}
	return gorm.ErrRecordNotFound
}
