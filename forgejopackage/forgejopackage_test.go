package forgejopackage

import (
	"archive/zip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"chameth.com/actions/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"howett.net/plist"
)

type request struct {
	Method string
	Path   string
	Auth   string
	Body   string
}

type fakeRegistry struct {
	mu       sync.Mutex
	requests []request
	status   map[string]int
}

func (f *fakeRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request{r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization"), string(body)})
	if status, ok := f.status[r.Method+" "+r.URL.EscapedPath()]; ok {
		w.WriteHeader(status)
		_, _ = w.Write([]byte("registry says no"))
	}
}

func setup(t *testing.T, ref string, status map[string]int) (*common.Context, *fakeRegistry) {
	reg := &fakeRegistry{status: status}
	server := httptest.NewServer(reg)
	t.Cleanup(server.Close)
	return &common.Context{
		Workspace:     t.TempDir(),
		ServerURL:     server.URL,
		Repository:    "someone/widget",
		Ref:           ref,
		DefaultBranch: "trunk",
	}, reg
}

func writeFile(t *testing.T, ctx *common.Context, name, content string) {
	require.NoError(t, os.WriteFile(filepath.Join(ctx.Workspace, name), []byte(content), 0o644))
}

func TestRun_archUploadsEachFileAndSkipsPublished(t *testing.T) {
	ctx, reg := setup(t, "refs/heads/trunk", map[string]int{"PUT /api/packages/me/arch/extra": http.StatusConflict})
	writeFile(t, ctx, "a.pkg.tar.zst", "a")
	writeFile(t, ctx, "b.pkg.tar.zst", "b")

	err := Run(ctx, Options{Token: "secret", Type: "arch", Files: "*.pkg.tar.zst", Owner: "me", Repository: "extra"})
	require.NoError(t, err)
	assert.Equal(
		t,
		[]request{
			{"PUT", "/api/packages/me/arch/extra", "token secret", "a"},
			{"PUT", "/api/packages/me/arch/extra", "token secret", "b"},
		},
		reg.requests,
	)
}

func TestRun_archDefaults(t *testing.T) {
	ctx, reg := setup(t, "refs/heads/feature", nil)
	writeFile(t, ctx, "a.pkg.tar.zst", "a")

	require.NoError(t, Run(ctx, Options{Token: "secret", Type: "arch", Files: "a.pkg.tar.zst"}))
	require.Len(t, reg.requests, 1)
	assert.Equal(t, "/api/packages/packages/arch/main", reg.requests[0].Path)
}

func TestRun_failureReportsStatusAndBodyButNotToken(t *testing.T) {
	ctx, _ := setup(t, "refs/heads/trunk", map[string]int{"PUT /api/packages/packages/arch/main": http.StatusForbidden})
	writeFile(t, ctx, "a.pkg.tar.zst", "a")

	err := Run(ctx, Options{Token: "secret", Type: "arch", Files: "a.pkg.tar.zst"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "403")
	assert.Contains(t, err.Error(), "registry says no")
	assert.NotContains(t, err.Error(), "secret")
}

func TestRun_unmatchedPatternFails(t *testing.T) {
	ctx, reg := setup(t, "refs/tags/v1.2.3", nil)
	writeFile(t, ctx, "a.tar.gz", "a")

	err := Run(ctx, Options{Token: "secret", Type: "generic", Files: "a.tar.gz, *.zip"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "*.zip")
	assert.Empty(t, reg.requests)
}

func TestRun_genericTagPublishesVersion(t *testing.T) {
	ctx, reg := setup(t, "refs/tags/v1.2.3", nil)
	writeFile(t, ctx, "a.tar.gz", "a")

	require.NoError(t, Run(ctx, Options{Token: "secret", Type: "generic", Files: "a.tar.gz"}))
	assert.Equal(
		t,
		[]request{
			{"PUT", "/api/packages/packages/generic/widget/1.2.3/a.tar.gz", "token secret", "a"},
		},
		reg.requests,
	)
}

func TestRun_genericTagAlreadyPublishedFails(t *testing.T) {
	ctx, _ := setup(t, "refs/tags/v1.2.3", map[string]int{
		"PUT /api/packages/packages/generic/widget/1.2.3/a.tar.gz": http.StatusConflict,
	})
	writeFile(t, ctx, "a.tar.gz", "a")

	err := Run(ctx, Options{Token: "secret", Type: "generic", Files: "a.tar.gz"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already published")
}

func TestRun_genericDefaultBranchReplacesDev(t *testing.T) {
	ctx, reg := setup(t, "refs/heads/trunk", map[string]int{
		"DELETE /api/packages/packages/generic/thing/dev": http.StatusNotFound,
	})
	writeFile(t, ctx, "a.tar.gz", "a")

	require.NoError(t, Run(ctx, Options{Token: "secret", Type: "generic", Files: "a.tar.gz", Name: "thing"}))
	assert.Equal(
		t,
		[]request{
			{"DELETE", "/api/packages/packages/generic/thing/dev", "token secret", ""},
			{"PUT", "/api/packages/packages/generic/thing/dev/a.tar.gz", "token secret", "a"},
		},
		reg.requests,
	)
}

func TestRun_genericOtherRefsPublishNothing(t *testing.T) {
	for _, ref := range []string{"refs/heads/feature", "refs/tags/release-1", "refs/pull/1/head"} {
		t.Run(ref, func(t *testing.T) {
			ctx, reg := setup(t, ref, nil)
			writeFile(t, ctx, "a.tar.gz", "a")

			require.NoError(t, Run(ctx, Options{Token: "secret", Type: "generic", Files: "a.tar.gz"}))
			assert.Empty(t, reg.requests)
		})
	}
}

func TestRun_genericExplicitVersion(t *testing.T) {
	ctx, reg := setup(t, "refs/heads/feature", nil)
	writeFile(t, ctx, "a.tar.gz", "a")

	require.NoError(t, Run(ctx, Options{Token: "secret", Type: "generic", Files: "a.tar.gz", Version: "9"}))
	require.Len(t, reg.requests, 1)
	assert.Equal(t, "/api/packages/packages/generic/widget/9/a.tar.gz", reg.requests[0].Path)
}

func TestRun_genericBranchWithoutDefaultBranchFails(t *testing.T) {
	ctx, _ := setup(t, "refs/heads/trunk", nil)
	ctx.DefaultBranch = ""
	writeFile(t, ctx, "a.tar.gz", "a")

	require.Error(t, Run(ctx, Options{Token: "secret", Type: "generic", Files: "a.tar.gz"}))
}

func TestRun_rejectsInputsForOtherType(t *testing.T) {
	ctx, _ := setup(t, "refs/tags/v1.0.0", nil)
	writeFile(t, ctx, "a", "a")

	require.Error(t, Run(ctx, Options{Token: "secret", Type: "arch", Files: "a", Version: "1"}))
	require.Error(t, Run(ctx, Options{Token: "secret", Type: "generic", Files: "a", Repository: "main"}))
	require.Error(t, Run(ctx, Options{Token: "secret", Type: "rpm", Files: "a"}))
}

func writeIPA(t *testing.T, ctx *common.Context, name string, info map[string]any, format int) {
	data, err := plist.Marshal(info, format)
	require.NoError(t, err)

	f, err := os.Create(filepath.Join(ctx.Workspace, name))
	require.NoError(t, err)
	defer f.Close()
	zw := zip.NewWriter(f)
	w, err := zw.Create("Payload/Widget.app/Info.plist")
	require.NoError(t, err)
	_, err = w.Write(data)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
}

func TestRun_iosManifest(t *testing.T) {
	ctx, reg := setup(t, "refs/tags/v2.0.0", nil)
	writeIPA(
		t,
		ctx,
		"Widget & Co.ipa",
		map[string]any{
			"CFBundleIdentifier":         "com.example.widget",
			"CFBundleShortVersionString": "2.0",
			"CFBundleVersion":            "417",
			"CFBundleName":               "Widget",
			"CFBundleDisplayName":        "Widget <Pro>",
		},
		plist.BinaryFormat,
	)

	require.NoError(t, Run(ctx, Options{
		Token:       "secret",
		Type:        "generic",
		Files:       "*.ipa",
		IOSManifest: "Widget & Co.ipa",
	}))
	require.Len(t, reg.requests, 2)
	assert.Equal(t, "/api/packages/packages/generic/widget/2.0.0/Widget%20&%20Co.ipa", reg.requests[0].Path)
	assert.Equal(t, "/api/packages/packages/generic/widget/2.0.0/manifest.plist", reg.requests[1].Path)

	var manifest struct {
		Items []struct {
			Assets []struct {
				Kind string `plist:"kind"`
				URL  string `plist:"url"`
			} `plist:"assets"`
			Metadata map[string]string `plist:"metadata"`
		} `plist:"items"`
	}
	format, err := plist.Unmarshal([]byte(reg.requests[1].Body), &manifest)
	require.NoError(t, err)
	assert.Equal(t, plist.XMLFormat, format)
	require.Len(t, manifest.Items, 1)
	require.Len(t, manifest.Items[0].Assets, 1)
	assert.Equal(t, "software-package", manifest.Items[0].Assets[0].Kind)
	assert.Equal(t, ctx.ServerURL+reg.requests[0].Path, manifest.Items[0].Assets[0].URL)
	assert.Equal(
		t,
		map[string]string{
			"bundle-identifier": "com.example.widget",
			"bundle-version":    "417",
			"kind":              "software",
			"title":             "Widget <Pro>",
		},
		manifest.Items[0].Metadata,
	)
}

func TestRun_iosManifestFallsBackToBundleName(t *testing.T) {
	ctx, reg := setup(t, "refs/tags/v2.0.0", nil)
	writeIPA(
		t,
		ctx,
		"w.ipa",
		map[string]any{
			"CFBundleIdentifier": "com.example.widget",
			"CFBundleVersion":    "417",
			"CFBundleName":       "Widget",
		},
		plist.XMLFormat,
	)

	require.NoError(t, Run(ctx, Options{Token: "secret", Type: "generic", Files: "w.ipa", IOSManifest: "w.ipa"}))
	assert.Contains(t, reg.requests[1].Body, "<string>Widget</string>")
}

func TestRun_iosManifestMustBeAPublishedFile(t *testing.T) {
	ctx, reg := setup(t, "refs/tags/v2.0.0", nil)
	writeFile(t, ctx, "a.tar.gz", "a")

	require.Error(t, Run(ctx, Options{Token: "secret", Type: "generic", Files: "a.tar.gz", IOSManifest: "w.ipa"}))
	assert.Empty(t, reg.requests)
}
