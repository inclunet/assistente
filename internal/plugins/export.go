package plugins

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrBuilderDestination = errors.New("PLUGIN_BUILDER_DESTINATION")
var ErrBuilderProjectChanged = errors.New("PLUGIN_PROJECT_CHANGED")

// ExportBuilder uses the same package and revision for a picked or a supplied destination.
// choose returns an empty path on cancellation. A new unsaved draft has no ID or revision.
func (i *Inventory) ExportBuilder(ctx context.Context, project BuilderProject, digest string, sources map[string]MCPDistribution, choose func(string) (string, error), verifyDestination func(string, *os.Root) error, admit commandsecurity.Admission) (string, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return "", err
	}
	if (project.ID == "") != (project.Revision == 0) || project.Revision < 0 {
		return "", ErrBuilderProjectChanged
	}
	checkRevision := func(tx *gorm.DB) error {
		if project.ID == "" {
			return nil
		}
		var count int64
		if err := tx.Model(&database.PluginProject{}).Where("user_id=? AND id=? AND revision=?", owner, project.ID, project.Revision).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return ErrBuilderProjectChanged
		}
		return nil
	}
	if err := checkRevision(i.db.WithContext(ctx)); err != nil {
		return "", err
	}
	_, snapshot, err := i.BuildPackageWithDistributions(ctx, project.Selection, sources)
	if err != nil {
		return "", err
	}
	if digest == "" || snapshot.Digest != digest {
		return "", errors.Join(ErrPackageChanged, errors.New("PLUGIN_BUILDER_CHANGED"))
	}
	if err := admit.Check(); err != nil {
		return "", err
	}
	file, err := choose(snapshot.Manifest.Name + ".zip")
	if err != nil || file == "" {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := admit.Check(); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(filepath.Dir(file))
	if err != nil {
		return "", ErrBuilderDestination
	}
	defer func() { _ = root.Close() }()
	if verifyDestination != nil {
		if err := verifyDestination(file, root); err != nil {
			return "", err
		}
	}
	data, current, err := i.BuildPackageWithDistributions(ctx, project.Selection, sources)
	if err != nil {
		return "", err
	}
	if current.Digest != digest {
		return "", errors.Join(ErrPackageChanged, errors.New("PLUGIN_BUILDER_CHANGED"))
	}
	tmp := ".assistente-plugin-" + uuid.NewString() + ".tmp"
	writer, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", ErrBuilderDestination
	}
	defer func() { _ = root.Remove(tmp) }()
	if _, err = writer.Write(data); err == nil {
		err = writer.Sync()
	}
	closeErr := writer.Close()
	if err != nil || closeErr != nil {
		return "", ErrBuilderDestination
	}
	published := false
	publish := func(tx *gorm.DB) error {
		if err := checkRevision(tx); err != nil {
			return err
		}
		if verifyDestination != nil {
			if err := verifyDestination(file, root); err != nil {
				return err
			}
		}
		return admit(tx, func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			pinned, err := root.Stat(".")
			if err != nil {
				return ErrBuilderDestination
			}
			current, err := os.Stat(filepath.Dir(file))
			if err != nil || !os.SameFile(pinned, current) {
				return ErrBuilderDestination
			}
			if err := root.Rename(tmp, filepath.Base(file)); err != nil {
				return ErrBuilderDestination
			}
			published = true
			return nil
		})
	}
	if project.ID == "" {
		err = publish(nil)
	} else {
		err = database.WithSQLiteImmediateTransactionOnce(ctx, time.Now().Add(5*time.Second), i.db, "plugins.builder.export", publish)
	}
	// The transaction only pinned the revision. A later rollback cannot undo the rename.
	if published {
		return file, nil
	}
	return "", err
}
