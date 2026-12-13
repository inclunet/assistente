package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/plugincatalog"
	"assistente/internal/pluginpackage"
	"gorm.io/gorm"
)

type repositoryQuery struct {
	owner, id string
	cancel    context.CancelFunc
}

// All inventory views share the registry. Register before reading the row so
// a concurrent deletion either cancels this read or precedes its lookup.
type repositoryQueries struct {
	mu     sync.Mutex
	active map[*repositoryQuery]struct{}
}

func (q *repositoryQueries) start(ctx context.Context, owner, id string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	query := &repositoryQuery{owner, id, cancel}
	q.mu.Lock()
	if q.active == nil {
		q.active = make(map[*repositoryQuery]struct{})
	}
	q.active[query] = struct{}{}
	q.mu.Unlock()
	return ctx, func() {
		q.mu.Lock()
		delete(q.active, query)
		q.mu.Unlock()
		cancel()
	}
}

func (q *repositoryQueries) cancel(owner, id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for query := range q.active {
		if query.owner == owner && query.id == id {
			query.cancel()
		}
	}
}

type Repository struct {
	ID       string                `json:"id"`
	Origin   string                `json:"origin"`
	Revision string                `json:"revision"`
	Updated  time.Time             `json:"updated"`
	Indices  []plugincatalog.Index `json:"indices"`
}

func (i *Inventory) Repositories(ctx context.Context) ([]Repository, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var rows []database.PluginRepository
	if err := i.db.WithContext(ctx).Where("user_id=?", owner).Order("origin").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]Repository, 0, len(rows))
	for _, row := range rows {
		item := Repository{ID: row.ID, Origin: row.Origin, Revision: row.Revision, Updated: row.UpdatedAt}
		if err := json.Unmarshal(row.Indices, &item.Indices); err != nil {
			return nil, err
		}
		// Catalog rows group identical packages across platform indices. Inspection
		// reloads the stored source, including its explicit port, by format and name.
		for _, index := range item.Indices {
			for n := range index.Entries {
				entry := &index.Entries[n]
				entry.Path = entry.PackageIdentity()
			}
		}
		result = append(result, item)
	}
	return result, nil
}

// WithRepositoryRead applies the calling tool's filesystem permissions to local catalog reads.
func (i *Inventory) WithRepositoryRead(read func(context.Context, string) (string, error)) *Inventory {
	view := *i
	view.repositoryRead = read
	return &view
}

func (i *Inventory) checkRepositoryFile(ctx context.Context) pluginpackage.ReadCheck {
	if i.repositoryRead == nil {
		return nil
	}
	return func(path string, opened os.FileInfo) error {
		authorized, err := i.repositoryRead(ctx, path)
		if err != nil {
			return err
		}
		info, err := os.Stat(authorized)
		if err != nil || !os.SameFile(info, opened) {
			return ErrInstallationChanged
		}
		return nil
	}
}

// Refresh uses the stored origin.
// Compare-and-swap prevents a refresh from recreating a removed repository.
func (i *Inventory) SaveRepository(ctx context.Context, absolute, id, expected string, admit commandsecurity.Admission) error {
	return i.saveRepository(ctx, absolute, id, expected, "", admit)
}
func (i *Inventory) AddRepositoryIndex(ctx context.Context, filename string, admit commandsecurity.Admission) error {
	root, err := plugincatalog.IndexDirectory(filename)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(root, filename)
	if err != nil {
		return err
	}
	return i.saveRepository(ctx, root, "", "", filepath.ToSlash(relative), admit)
}
func (i *Inventory) saveRepository(ctx context.Context, absolute, id, expected string, selected string, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if admit == nil {
		return database.ErrUserScopeRequired
	}
	expectedRoot := ""
	if id != "" {
		var done func()
		ctx, done = i.queries.start(ctx, owner, id)
		defer done()
		var row database.PluginRepository
		if err := i.db.WithContext(ctx).Where("id=? AND user_id=? AND revision=?", id, owner, expected).Take(&row).Error; err != nil {
			return err
		}
		if strings.HasPrefix(row.RootID, localZIPPrefix) {
			return i.saveLocalArchive(ctx, owner, row.Origin, id, expected, "", admit)
		}
		if strings.HasPrefix(row.Origin, "https://") {
			return i.saveRemote(ctx, repositoryDownloadURL(row), row.CredentialRef, &row, strings.HasPrefix(row.RootID, gitRevisionPrefix), admit)
		}
		absolute = row.Origin
		expectedRoot = row.RootID
	}
	if i.repositoryRead != nil {
		absolute, err = i.repositoryRead(ctx, absolute)
		if err != nil {
			return err
		}
	}
	if !filepath.IsAbs(absolute) {
		return errors.New("invalid repository path")
	}
	origin, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return err
	}
	if id != "" && origin != absolute {
		return ErrInstallationChanged
	}
	root, err := os.OpenRoot(origin)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	rootID, err := pluginpackage.RootIdentity(root)
	if err != nil {
		return err
	}
	if id != "" && expectedRoot != rootID {
		return ErrInstallationChanged
	}
	indices, err := plugincatalog.ReadSelectedRoot(root, selected, i.checkRepositoryFile(ctx))
	if err != nil {
		return err
	}
	return i.publishRepository(ctx, owner, origin, rootID, "", false, id, expected, indices, repositoryValidators{}, admit)
}

const localZIPPrefix = "zip:"

func InspectRepositoryZIP(filename string) ([]plugincatalog.Index, string, error) {
	return inspectRepositoryZIP(filename, nil)
}

func inspectRepositoryZIP(filename string, check pluginpackage.ReadCheck) ([]plugincatalog.Index, string, error) {
	archive, digest, err := pluginpackage.OpenCheckedArchive(filename, check)
	if err != nil {
		return nil, "", err
	}
	prefix := plugincatalog.ArchivePrefix(archive)
	indices, err := plugincatalog.ReadIndices(func(name string) ([]byte, error) { return archive.Read(prefix+name, 10<<20) })
	return indices, digest, err
}
func (i *Inventory) AddRepositoryZIP(ctx context.Context, filename, reviewed string, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	return i.saveLocalArchive(ctx, owner, filename, "", "", reviewed, admit)
}
func (i *Inventory) saveLocalArchive(ctx context.Context, owner, filename, id, expected, reviewed string, admit commandsecurity.Admission) error {
	if admit == nil {
		return database.ErrUserScopeRequired
	}
	if err := admit.Check(); err != nil {
		return err
	}
	indices, digest, err := inspectRepositoryZIP(filename, i.checkRepositoryFile(ctx))
	if err != nil {
		return err
	}
	if reviewed != "" && digest != reviewed {
		return errors.Join(ErrPackageChanged, errors.New("PLUGIN_REPOSITORY_PREVIEW_CHANGED"))
	}
	return i.publishRepository(ctx, owner, filename, localZIPPrefix+digest, "", false, id, expected, indices, repositoryValidators{}, admit)
}

func (i *Inventory) publishRepository(ctx context.Context, owner, origin, rootID, ref string, explicitHTTPSPort bool, id, expected string, indices []plugincatalog.Index, cache repositoryValidators, admit commandsecurity.Admission) error {
	data, err := json.Marshal(indices)
	if err != nil {
		return err
	}
	hashInput := data
	if strings.HasPrefix(origin, "https://") || strings.HasPrefix(rootID, localZIPPrefix) {
		hashInput = append(append([]byte(rootID), 0), data...)
	}
	digest := sha256.Sum256(hashInput)
	revision := hex.EncodeToString(digest[:])
	if strings.HasPrefix(origin, "https://") {
		revision = remoteCatalogRevisionPrefix + revision
	}
	publish, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return database.WithSQLiteAdmittedCommit(publish, i.db, "plugins.repository.save", func(tx *gorm.DB) error {
		if id == "" {
			var existing database.PluginRepository
			lookup := tx.Where("user_id=? AND origin=?", owner, origin).Take(&existing).Error
			if lookup == nil {
				if strings.HasPrefix(rootID, gitRevisionPrefix) != strings.HasPrefix(existing.RootID, gitRevisionPrefix) {
					return errGitFormat
				}
				if ref != existing.CredentialRef {
					return errors.New("PLUGIN_REPOSITORY_ACCESS_CHANGED")
				}
				if explicitHTTPSPort && !existing.ExplicitHTTPSPort {
					return tx.Model(&existing).Update("ExplicitHTTPSPort", true).Error
				}
				return nil
			}
			if !errors.Is(lookup, gorm.ErrRecordNotFound) {
				return lookup
			}
			return tx.Create(&database.PluginRepository{ArchiveETag: cache.etag, ArchiveLastModified: cache.modified, UserID: owner, Origin: origin, ExplicitHTTPSPort: explicitHTTPSPort, RootID: rootID, CredentialRef: ref, Indices: data, Revision: revision}).Error
		}
		result := tx.Model(&database.PluginRepository{}).Where("id=? AND user_id=? AND revision=?", id, owner, expected).Updates(map[string]any{"indices": data, "revision": revision, "root_id": rootID, "archive_etag": cache.etag, "archive_last_modified": cache.modified})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrInstallationChanged
		}
		return nil
	}, admit)
}

func (i *Inventory) RemoveRepository(ctx context.Context, id, revision string, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if admit == nil {
		return database.ErrUserScopeRequired
	}
	publish, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = database.WithSQLiteAdmittedCommit(publish, i.db, "plugins.repository.remove", func(tx *gorm.DB) error {
		result := tx.Where("user_id=? AND id=? AND revision=?", owner, id, revision).Delete(&database.PluginRepository{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrInstallationChanged
		}
		return nil
	}, admit)
	if err == nil {
		i.queries.cancel(owner, id)
	}
	return err
}

func (i *Inventory) InspectRepositoryEntry(ctx context.Context, id, revision string, format plugincatalog.Format, name string) (*pluginpackage.LocalSnapshot, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	ctx, done := i.queries.start(ctx, owner, id)
	defer done()
	var row database.PluginRepository
	if err := i.db.WithContext(ctx).Where("user_id=? AND id=? AND revision=?", owner, id, revision).Take(&row).Error; err != nil {
		return nil, err
	}
	var indices []plugincatalog.Index
	if err := json.Unmarshal(row.Indices, &indices); err != nil {
		return nil, err
	}
	for _, index := range indices {
		if index.Format != format {
			continue
		}
		for _, entry := range index.Entries {
			if entry.Name != name {
				continue
			}
			if entry.Diagnostic != "" {
				return nil, ErrComponentUnavailable
			}
			snap, err := i.repositoryPackage(ctx, row, entry)
			if err != nil {
				return nil, err
			}
			if snap.Manifest.Name != entry.Name {
				return nil, ErrPackageChanged
			}
			if entry.Authentication != "" {
				for _, component := range DiscoverComponents(snap) {
					if component.Kind == "mcp" {
						if entry.Authentication == "ON_USE" {
							return nil, errors.New("PLUGIN_AUTH_ON_USE")
						}
						return nil, errors.New("PLUGIN_AUTH_ON_INSTALL")
					}
				}
			}
			snap.DiscoveryAuthentication = entry.Authentication
			snap.DiscoveryRepositoryID = row.ID
			snap.DiscoveryRepositoryRevision = row.Revision
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return snap, nil
		}
	}
	return nil, ErrComponentUnavailable
}

// InspectLocalSource reads the package under the caller's native file policy.
func (i *Inventory) InspectLocalSource(ctx context.Context, file string, archive bool) (*pluginpackage.LocalSnapshot, error) {
	if archive {
		return pluginpackage.InspectCheckedZIP(file, i.checkRepositoryFile(ctx))
	}
	return pluginpackage.InspectCheckedDirectory(file, i.checkRepositoryFile(ctx))
}
