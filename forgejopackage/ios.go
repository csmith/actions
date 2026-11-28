package forgejopackage

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"path"

	"howett.net/plist"
)

type iosApp struct {
	BundleID string
	Version  string
	Title    string
}

func readIPA(file string) (*iosApp, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, fmt.Errorf("failed to open %s: %w", file, err)
	}
	defer zr.Close()

	for _, f := range zr.File {
		if ok, _ := path.Match("Payload/*.app/Info.plist", f.Name); ok {
			return readInfoPlist(f)
		}
	}
	return nil, fmt.Errorf("no Payload/*.app/Info.plist in %s", file)
}

func readInfoPlist(f *zip.File) (*iosApp, error) {
	type infoPlist struct {
		BundleID    string `plist:"CFBundleIdentifier"`
		Version     string `plist:"CFBundleShortVersionString"`
		DisplayName string `plist:"CFBundleDisplayName"`
		Name        string `plist:"CFBundleName"`
	}

	r, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("failed to open %s: %w", f.Name, err)
	}
	defer r.Close()

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", f.Name, err)
	}

	info := infoPlist{}
	if _, err := plist.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", f.Name, err)
	}

	app := &iosApp{BundleID: info.BundleID, Version: info.Version, Title: info.DisplayName}
	if app.Title == "" {
		app.Title = info.Name
	}
	if app.BundleID == "" || app.Version == "" || app.Title == "" {
		return nil, errors.New("Info.plist is missing the bundle identifier, version or name")
	}
	return app, nil
}

// iosManifest builds the over-the-air install manifest that an
// itms-services:// link points at.
func iosManifest(app *iosApp, ipaURL string) ([]byte, error) {
	type asset struct {
		Kind string `plist:"kind"`
		URL  string `plist:"url"`
	}
	type metadata struct {
		BundleID string `plist:"bundle-identifier"`
		Version  string `plist:"bundle-version"`
		Kind     string `plist:"kind"`
		Title    string `plist:"title"`
	}
	type item struct {
		Assets   []asset  `plist:"assets"`
		Metadata metadata `plist:"metadata"`
	}
	type manifest struct {
		Items []item `plist:"items"`
	}

	return plist.MarshalIndent(
		manifest{
			Items: []item{{
				Assets: []asset{
					{Kind: "software-package", URL: ipaURL},
				},
				Metadata: metadata{
					BundleID: app.BundleID,
					Version:  app.Version,
					Kind:     "software",
					Title:    app.Title,
				},
			}},
		},
		plist.XMLFormat,
		"\t",
	)
}
