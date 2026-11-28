package main

import (
	"flag"
	"fmt"
	"os"

	"chameth.com/actions/common"
	"chameth.com/actions/forgejopackage"
)

var (
	packageType = flag.String("type", "", "Package type: arch or generic")
	files       = flag.String("files", "", "Comma-separated list of file paths or glob patterns to publish")
	owner       = flag.String("owner", "", "Owner of the package (default packages)")
	repository  = flag.String("repository", "", "Arch repository to publish to (default main)")
	name        = flag.String("name", "", "Generic package name (default the repository's name)")
	version     = flag.String("version", "", "Generic package version (default from the ref)")
	iosManifest = flag.String("ios-manifest", "", "Name of a signed .ipa to publish an install manifest for")
	debug       = flag.Bool("debug", false, "Enable debug logging")
)

func main() {
	ctx, err := common.ContextFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	flag.Parse()

	common.ConfigureLogging(*debug)

	token, ok := os.LookupEnv("TOKEN")
	if !ok || token == "" {
		fmt.Fprintf(os.Stderr, "Error: TOKEN environment variable not set\n")
		os.Exit(1)
	}

	err = forgejopackage.Run(ctx, forgejopackage.Options{
		Token:       token,
		Type:        *packageType,
		Files:       *files,
		Owner:       *owner,
		Repository:  *repository,
		Name:        *name,
		Version:     *version,
		IOSManifest: *iosManifest,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
