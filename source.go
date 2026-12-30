// Package hl holds the part of hl's own source that hl carries inside its binary: what the
// backup rotation image is built from. Building it on the user's Docker works for every platform
// hl runs on, and needs no published image.
package hl

import "embed"

// RotationSource is internal/rotation/service and the packages it imports. A new file in one of
// them must be listed here; TestRotationSourceBuilds fails otherwise.
//
//go:embed internal/rotation/service/main.go internal/rotation/rotation.go
//go:embed internal/defaults/defaults.go
//go:embed internal/fsutil/fsutil.go internal/fsutil/lock_unix.go internal/fsutil/lock_other.go
//go:embed internal/fsutil/open_unix.go internal/fsutil/open_other.go
//go:embed internal/fsutil/stat_unix.go internal/fsutil/stat_windows.go
var RotationSource embed.FS
