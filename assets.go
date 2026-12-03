// Package spawny holds the files embedded into the binary: harness manifests
// and the base image build context.
package spawny

import "embed"

// Harnesses contains the built-in harness manifests (harnesses/*.yaml).
//
//go:embed harnesses/*.yaml
var Harnesses embed.FS

// BaseImage contains the build context of the shared base image.
//
//go:embed images/base
var BaseImage embed.FS
