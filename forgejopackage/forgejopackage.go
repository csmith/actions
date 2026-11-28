package forgejopackage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"chameth.com/actions/common"
)

type Options struct {
	Token string
	Type  string
	Files string
	Owner string

	// Arch only.
	Repository string

	// Generic only.
	Name        string
	Version     string
	IOSManifest string
}

func Run(ctx *common.Context, opts Options) error {
	files, err := matchFiles(ctx, opts.Files)
	if err != nil {
		return err
	}

	owner := opts.Owner
	if owner == "" {
		owner = "packages"
	}

	reg := &registry{
		baseURL: strings.TrimSuffix(ctx.ServerURL, "/") + "/api/packages/" + url.PathEscape(owner),
		token:   opts.Token,
		client:  http.DefaultClient,
	}

	switch opts.Type {
	case "arch":
		if opts.Name != "" || opts.Version != "" || opts.IOSManifest != "" {
			return errors.New("name, version and ios-manifest only apply to generic packages")
		}
		repository := opts.Repository
		if repository == "" {
			repository = "main"
		}
		return publishArch(reg, repository, files)
	case "generic":
		if opts.Repository != "" {
			return errors.New("repository only applies to arch packages")
		}
		return publishGeneric(ctx, reg, opts, files)
	default:
		return fmt.Errorf("unknown package type %q: must be arch or generic", opts.Type)
	}
}

func publishArch(reg *registry, repository string, files []string) error {
	for _, file := range files {
		slog.Info("Publishing Arch package", "file", file, "repository", repository)
		err := reg.uploadFile("/arch/"+url.PathEscape(repository), file)
		if hasStatus(err, http.StatusConflict) {
			slog.Info("Arch package is already published", "file", file)
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to publish %s: %w", file, err)
		}
	}
	return nil
}

func publishGeneric(ctx *common.Context, reg *registry, opts Options, files []string) error {
	version := opts.Version
	if version == "" {
		var err error
		version, err = defaultVersion(ctx)
		if err != nil {
			return err
		}
		if version == "" {
			slog.Info("Only the default branch and v* tags are published", "ref", ctx.Ref)
			return nil
		}
	}

	name := opts.Name
	if name == "" {
		name = path.Base(ctx.Repository)
	}

	versionPath := "/generic/" + url.PathEscape(name) + "/" + url.PathEscape(version)

	var app *iosApp
	var manifest []byte
	if opts.IOSManifest != "" {
		ipa, err := findFile(files, opts.IOSManifest)
		if err != nil {
			return err
		}
		if app, err = readIPA(ipa); err != nil {
			return err
		}
		ipaURL := reg.baseURL + versionPath + "/" + url.PathEscape(filepath.Base(ipa))
		if manifest, err = iosManifest(app, ipaURL); err != nil {
			return err
		}
	}

	if version == "dev" {
		slog.Info("Removing previous dev build", "name", name)
		err := reg.do(http.MethodDelete, versionPath, nil, 0)
		if err != nil && !hasStatus(err, http.StatusNotFound) {
			return fmt.Errorf("failed to remove previous dev build: %w", err)
		}
	}

	for _, file := range files {
		slog.Info("Publishing generic package file", "file", file, "name", name, "version", version)
		if err := reg.uploadFile(versionPath+"/"+url.PathEscape(filepath.Base(file)), file); err != nil {
			return genericUploadError(filepath.Base(file), version, err)
		}
	}

	if manifest == nil {
		return nil
	}

	manifestPath := versionPath + "/manifest.plist"
	if err := reg.upload(manifestPath, bytes.NewReader(manifest), int64(len(manifest))); err != nil {
		return genericUploadError("manifest.plist", version, err)
	}

	slog.Info("Published iOS app", "title", app.Title, "app_version", app.Version, "bundle_id", app.BundleID)
	fmt.Fprintf(
		os.Stderr,
		"Install it from: itms-services://?action=download-manifest&url=%s\n",
		reg.baseURL+manifestPath,
	)
	return nil
}

func genericUploadError(file, version string, err error) error {
	if hasStatus(err, http.StatusConflict) {
		return fmt.Errorf("%s is already published for version %s", file, version)
	}
	return fmt.Errorf("failed to publish %s: %w", file, err)
}

// defaultVersion returns the version to publish for the current ref, or an
// empty string if the ref shouldn't be published.
func defaultVersion(ctx *common.Context) (string, error) {
	if tag := ctx.Tag(); tag != "" {
		if v, ok := strings.CutPrefix(tag, "v"); ok {
			return v, nil
		}
		return "", nil
	}

	branch, ok := strings.CutPrefix(ctx.Ref, "refs/heads/")
	if !ok {
		return "", nil
	}
	if ctx.DefaultBranch == "" {
		return "", errors.New("unable to determine the repository's default branch from the event payload")
	}
	if branch == ctx.DefaultBranch {
		return "dev", nil
	}
	return "", nil
}

func matchFiles(ctx *common.Context, patterns string) ([]string, error) {
	var files []string
	for pattern := range strings.SplitSeq(patterns, ",") {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}

		matches, err := filepath.Glob(ctx.ResolvePath(pattern))
		if err != nil {
			return nil, fmt.Errorf("invalid glob pattern %q: %w", pattern, err)
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("no files matched %q", pattern)
		}
		files = append(files, matches...)
	}

	if len(files) == 0 {
		return nil, errors.New("no files given to publish")
	}
	return files, nil
}

func findFile(files []string, name string) (string, error) {
	for _, file := range files {
		if filepath.Base(file) == name {
			return file, nil
		}
	}
	return "", fmt.Errorf("ios-manifest %q is not one of the files being published", name)
}

type registry struct {
	baseURL string
	token   string
	client  *http.Client
}

type statusError struct {
	Status int
	Body   string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.Status, strings.TrimSpace(e.Body))
}

func hasStatus(err error, status int) bool {
	statusErr, ok := errors.AsType[*statusError](err)
	return ok && statusErr.Status == status
}

func (r *registry) uploadFile(path, file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	return r.upload(path, f, info.Size())
}

func (r *registry) upload(path string, body io.Reader, size int64) error {
	return r.do(http.MethodPut, path, body, size)
}

func (r *registry) do(method, path string, body io.Reader, size int64) error {
	req, err := http.NewRequestWithContext(context.Background(), method, r.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+r.token)
	if body != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", "application/octet-stream")
	}

	res, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode >= 200 && res.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, res.Body)
		return nil
	}

	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return &statusError{Status: res.StatusCode, Body: string(b)}
}
