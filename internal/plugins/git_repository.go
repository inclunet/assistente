package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"assistente/internal/credentials"
	"assistente/internal/plugincatalog"
	"assistente/internal/pluginpackage"
	httpclient "assistente/internal/tools/http"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
)

const gitRevisionPrefix = "git:"
const gitPackedLimit = 32 << 20
const gitTreeLimit = 128 << 20
const gitEntryLimit = 16384
const gitRefLookupDepth = 16

var errRepositoryCredential = errors.New("PLUGIN_REPOSITORY_CREDENTIAL")
var errGitSelection = errors.New("PLUGIN_REPOSITORY_GIT_SELECTION")
var errGitFormat = errors.New("PLUGIN_REPOSITORY_GIT")

// Keep all Git HTTP calls on the application's session-bound credential and
// network policy. Limit both discovery and pack responses before decoding.
type gitHTTPTransport struct {
	client             *httpclient.Client
	explicitAuthority  string
	discoveredPath     string
	remainingPackBytes int64
}

func (t *gitHTTPTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// go-git omits HTTPS port 443 when rendering its endpoint. Restore the
	// selected authority before the application resolves network consent.
	if t.explicitAuthority != "" && req.URL.Scheme == "https" && req.URL.Port() == "" && strings.EqualFold(req.URL.Host+":443", t.explicitAuthority) {
		req = req.Clone(req.Context())
		req.URL.Host = t.explicitAuthority
		req.Host = t.explicitAuthority
	}
	res, err := t.client.Do(req.Context(), req)
	if err != nil {
		return nil, err
	}
	body := res.Body
	defer func() { _ = body.Close() }()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, credentials.ErrCredentialResolution
	}
	if res.StatusCode != http.StatusOK {
		return nil, errGitFormat
	}
	limit := t.remainingPackBytes
	if req.Method == http.MethodGet {
		limit = 2 << 20
	}
	if res.ContentLength > limit {
		return nil, pluginpackage.ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, pluginpackage.ErrTooLarge
	}
	if req.Method == http.MethodPost {
		t.remainingPackBytes -= int64(len(data))
	}
	if req.Method == http.MethodGet && res.Request != nil {
		if selected, ok := strings.CutSuffix(res.Request.URL.EscapedPath(), "/info/refs"); ok {
			t.discoveredPath = selected
		}
	}
	res.Body = io.NopCloser(bytes.NewReader(data))
	return res, nil
}

// go-git v5 stores transport failures in Err without implementing Unwrap.
func gitFailure(err error) error {
	var wrapped *plumbing.UnexpectedError
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	var blocked *httpclient.BlockedDestinationError
	switch {
	case errors.As(err, &blocked):
		return errors.New("PLUGIN_REPOSITORY_NETWORK_DENIED")
	case errors.Is(err, credentials.ErrCredentialResolution):
		return errRepositoryCredential
	case errors.Is(err, errGitSelection):
		return errGitSelection
	case errors.Is(err, pluginpackage.ErrTooLarge):
		return errors.New("PLUGIN_REPOSITORY_TOO_LARGE")
	default:
		return errGitFormat
	}
}

func readGitRepository(ctx context.Context, client *httpclient.Client, origin, known string, selection plugincatalog.Entry) (*pluginpackage.Archive, string, error) {
	endpoint, err := transport.NewEndpoint(origin)
	if err != nil {
		return nil, "", errGitFormat
	}
	u, err := plugincatalog.GitURL(origin)
	if err != nil {
		return nil, "", err
	}
	// go-git renders Endpoint.Path literally, also after discovery redirects.
	endpoint.Path = u.EscapedPath()
	gitTransport := &gitHTTPTransport{client: client, remainingPackBytes: gitPackedLimit}
	if endpoint.Port == 443 {
		gitTransport.explicitAuthority = plugincatalog.AddressHost(u, false)
	}
	gitClient := githttp.NewClientWithOptions(&http.Client{Transport: gitTransport}, &githttp.ClientOptions{RedirectPolicy: githttp.NoFollowRedirects})
	session, err := gitClient.NewUploadPackSession(endpoint, nil)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = session.Close() }()
	refs, err := session.AdvertisedReferencesContext(ctx)
	if err != nil {
		return nil, "", err
	}
	if gitTransport.discoveredPath != "" {
		endpoint.Path = gitTransport.discoveredPath
	}
	if !refs.Capabilities.Supports(capability.Shallow) {
		return nil, "", errGitFormat
	}
	target, err := selectedGitCommit(refs, selection)
	if err != nil {
		return nil, "", err
	}
	revision := gitRevisionPrefix + target.String()
	if revision == known {
		return nil, revision, nil
	}
	fetch := gitObjectFetch{session: session, storage: memory.NewStorage()}
	var filter packp.Filter
	if selection.GitSubdir != "" && refs.Capabilities.Supports(capability.Filter) {
		filter = packp.FilterTreeDepth(1)
	}
	want, depth := target, 1
	filter, err = fetch.commitPack(ctx, want, depth, filter)
	if errors.Is(err, errGitSelection) && selection.GitSHA != "" && selection.GitRef != "" {
		// No protocolo v1 o want de uma ref é seu ID anunciado. Um host
		// restritivo pode aceitar a ponta da branch ou o objeto da tag.
		ref, refErr := advertisedGitRef(refs, selection.GitRef, false)
		if refErr != nil || ref == target {
			return nil, "", errGitSelection
		}
		want, depth = ref, gitRefLookupDepth
		filter, err = fetch.commitPack(ctx, want, depth, filter)
	}
	if err != nil {
		return nil, "", err
	}
	commit, err := object.GetCommit(fetch.storage, target)
	if errors.Is(err, plumbing.ErrObjectNotFound) && selection.GitSHA != "" {
		return nil, "", errGitSelection
	}
	if err != nil {
		return nil, "", err
	}
	root := commit.TreeHash
	if selection.GitSubdir != "" {
		root, err = fetch.subtree(ctx, root, selection.GitSubdir, filter != "")
		if errors.Is(err, errUnadvertisedTree) {
			// O servidor aceita filtros, mas exige que o want seja anunciado.
			// Reutilize o mesmo alvo e o saldo dos limites da operação.
			if err = fetch.pack(ctx, want, depth, ""); err == nil {
				root, err = fetch.subtree(ctx, commit.TreeHash, selection.GitSubdir, false)
			}
		}
		if err != nil {
			return nil, "", err
		}
	}
	archive, err := gitTreeArchive(ctx, fetch.storage, root)
	return archive, revision, err
}

var errGitTreeDepth = errors.New("git server restricts tree filter to depth zero")
var errGitTreeFilter = errors.New("git server declined tree filter")
var errUnadvertisedTree = errors.New("git server declined subtree request")

type gitObjectFetch struct {
	session transport.UploadPackSession
	storage *memory.Storage
	budget  gitObjectBudget
}

// Um servidor pode anunciar filtros e aceitar apenas alguns tipos.
func (f *gitObjectFetch) commitPack(ctx context.Context, want plumbing.Hash, depth int, filter packp.Filter) (packp.Filter, error) {
	err := f.pack(ctx, want, depth, filter)
	if errors.Is(err, errGitTreeDepth) {
		filter = packp.FilterTreeDepth(0)
		err = f.pack(ctx, want, depth, filter)
	}
	if errors.Is(err, errGitTreeFilter) {
		return "", f.pack(ctx, want, depth, "")
	}
	return filter, err
}

func (f *gitObjectFetch) pack(ctx context.Context, want plumbing.Hash, depth int, filter packp.Filter) error {
	request := packp.NewUploadPackRequest()
	if depth > 0 {
		if err := request.Capabilities.Set(capability.Shallow); err != nil {
			return err
		}
		request.Depth = packp.DepthCommits(depth)
	}
	if filter != "" {
		if err := request.Capabilities.Set(capability.Filter); err != nil {
			return err
		}
		request.Filter = filter
	}
	request.Wants = []plumbing.Hash{want}
	response, err := f.session.UploadPack(ctx, request)
	if err != nil {
		// go-git v5 formats the protocol ERR packet without wrapping its type.
		message := strings.TrimSpace(strings.TrimPrefix(err.Error(), "error decoding upload-pack response: "))
		if filter == packp.FilterTreeDepth(1) && message == "tree filter allows max depth 0, but got 1" {
			return errGitTreeDepth
		}
		if filter != "" && message == "filter 'tree' not supported" {
			return errGitTreeFilter
		}
		if message == "upload-pack: not our ref "+want.String() {
			return errGitSelection
		}
		return err
	}
	defer func() { _ = response.Close() }()
	data, err := io.ReadAll(io.LimitReader(response, gitPackedLimit+1))
	if err != nil {
		return err
	}
	if len(data) > gitPackedLimit {
		return pluginpackage.ErrTooLarge
	}
	if err = f.budget.checkPack(ctx, data); err != nil {
		return err
	}
	return packfile.UpdateObjectStorage(f.storage, bytes.NewReader(data))
}

func (f *gitObjectFetch) subtree(ctx context.Context, root plumbing.Hash, dir string, filtered bool) (plumbing.Hash, error) {
	for _, name := range strings.Split(dir, "/") {
		tree, err := object.GetTree(f.storage, root)
		if filtered && errors.Is(err, plumbing.ErrObjectNotFound) {
			if err = f.pack(ctx, root, 0, packp.FilterTreeDepth(0)); err != nil {
				if errors.Is(err, errGitSelection) || errors.Is(err, errGitTreeFilter) {
					return plumbing.ZeroHash, errUnadvertisedTree
				}
				return plumbing.ZeroHash, err
			}
			tree, err = object.GetTree(f.storage, root)
		}
		if err != nil {
			return plumbing.ZeroHash, err
		}
		entry, err := tree.FindEntry(name)
		if err != nil || entry.Mode != filemode.Dir {
			return plumbing.ZeroHash, errGitSelection
		}
		root = entry.Hash
	}
	if filtered {
		if err := f.pack(ctx, root, 0, ""); err != nil {
			if errors.Is(err, errGitSelection) {
				return plumbing.ZeroHash, errUnadvertisedTree
			}
			return plumbing.ZeroHash, err
		}
	}
	return root, nil
}

// An explicit pin wins even if the publisher later moves or deletes the named ref.
func selectedGitCommit(refs *packp.AdvRefs, source plugincatalog.Entry) (plumbing.Hash, error) {
	if source.GitSHA != "" {
		return plumbing.NewHash(source.GitSHA), nil
	}
	if source.GitRef == "" {
		if refs.Head != nil {
			return *refs.Head, nil
		}
		return plumbing.ZeroHash, errGitFormat
	}
	return advertisedGitRef(refs, source.GitRef, true)
}

func advertisedGitRef(refs *packp.AdvRefs, ref string, peel bool) (plumbing.Hash, error) {
	names := []string{plumbing.NewBranchReferenceName(ref).String(), plumbing.NewTagReferenceName(ref).String()}
	if strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/") {
		names = []string{ref}
	}
	for _, name := range names {
		if hash, ok := refs.Peeled[name]; peel && ok {
			return hash, nil
		}
		if hash, ok := refs.References[name]; ok {
			return hash, nil
		}
	}
	return plumbing.ZeroHash, errGitSelection
}

// A delta's pack header bounds its instructions, not the resulting blob.
// Budget both passes before letting the decoder allocate reconstructed objects.
type gitObjectBudget struct {
	entries  uint32
	expanded int64
}

func (b *gitObjectBudget) checkPack(ctx context.Context, data []byte) error {
	scanner := packfile.NewScanner(bytes.NewReader(data))
	defer func() { _ = scanner.Close() }()
	_, count, err := scanner.Header()
	if err != nil {
		return err
	}
	if count > gitEntryLimit-b.entries {
		return pluginpackage.ErrTooLarge
	}
	b.entries += count
	total := b.expanded
	for range count {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := scanner.NextObjectHeader()
		if err != nil {
			return err
		}
		if h.Length < 0 || h.Length > 32<<20 || total+h.Length > gitTreeLimit {
			return pluginpackage.ErrTooLarge
		}
		total += h.Length
		var delta bytes.Buffer
		sink := io.Discard
		if h.Type == plumbing.OFSDeltaObject || h.Type == plumbing.REFDeltaObject {
			sink = &delta
		}
		n, _, err := scanner.NextObject(sink)
		if err != nil {
			return err
		}
		if n != h.Length {
			return errGitFormat
		}
		if sink != io.Discard {
			if _, err = binary.ReadUvarint(&delta); err != nil {
				return err
			}
			size, err := binary.ReadUvarint(&delta)
			if err != nil {
				return err
			}
			if size > 32<<20 || size > uint64(gitTreeLimit-total) {
				return pluginpackage.ErrTooLarge
			}
			total += int64(size)
		}
	}
	b.expanded = total
	_, err = scanner.Checksum()
	return err
}

type gitArchiveWriter struct {
	out       io.Writer
	remaining int
}

func (w *gitArchiveWriter) Write(data []byte) (int, error) {
	if len(data) > w.remaining {
		return 0, pluginpackage.ErrTooLarge
	}
	n, err := w.out.Write(data)
	w.remaining -= n
	return n, err
}

// Materialize the commit in memory with the existing portable archive reader.
// Tree reuse still counts towards the expanded byte and entry budgets.
func gitTreeArchive(ctx context.Context, storage *memory.Storage, root plumbing.Hash) (*pluginpackage.Archive, error) {
	var data bytes.Buffer
	writer := zip.NewWriter(&gitArchiveWriter{out: &data, remaining: gitTreeLimit})
	var total int64
	var entries int
	var walk func(plumbing.Hash, string, int) error
	walk = func(id plumbing.Hash, dir string, depth int) error {
		if depth > plugincatalog.GitMaxDirectoryDepth {
			return pluginpackage.ErrTooLarge
		}
		tree, err := object.GetTree(storage, id)
		if err != nil {
			return err
		}
		for _, e := range tree.Entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			entries++
			if entries > gitEntryLimit {
				return pluginpackage.ErrTooLarge
			}
			if !fs.ValidPath(e.Name) || e.Name == "." || strings.ContainsAny(e.Name, "/\\:") {
				return errGitFormat
			}
			if strings.EqualFold(e.Name, ".git") {
				continue
			}
			if len(dir)+len(e.Name)+1 > plugincatalog.GitMaxPathBytes {
				return pluginpackage.ErrTooLarge
			}
			name := path.Join(dir, e.Name)
			if e.Mode == filemode.Dir {
				if err := walk(e.Hash, name, depth+1); err != nil {
					return err
				}
				continue
			}
			if e.Mode != filemode.Regular && e.Mode != filemode.Executable {
				return errGitFormat
			}
			blob, err := object.GetBlob(storage, e.Hash)
			if err != nil {
				return err
			}
			if blob.Size < 0 || blob.Size > 32<<20 || total+blob.Size > gitTreeLimit {
				return pluginpackage.ErrTooLarge
			}
			total += blob.Size
			output, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
			if err != nil {
				return err
			}
			reader, err := blob.Reader()
			if err != nil {
				return err
			}
			_, err = io.CopyN(output, reader, blob.Size)
			closeErr := reader.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		}
		return nil
	}
	if err := walk(root, "", 0); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return pluginpackage.OpenArchive(data.Bytes())
}
