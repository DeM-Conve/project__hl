package gen

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/rotation"
)

// Rotation is the compose project of the backup rotation container.
type Rotation struct {
	Project, Image string
	BuildDir       string // the image's source, on this machine
	LockDir        string // the folders' lock files, on this machine
	UID, GID       int    // the backup folders' owner
	Folders        []rotation.Folder
}

// RotationDockerfile builds the image from hl's embedded source (standard library only, so the
// build downloads nothing but the Go image).
const RotationDockerfile = `FROM ` + defaults.RotationBuildImage + ` AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /rotation ./internal/rotation/service

FROM scratch
COPY --from=build /rotation /rotation
ENTRYPOINT ["/rotation"]
`

// RotationGoMod is the build's go.mod.
const RotationGoMod = "module " + defaults.ModulePath + "\n\ngo 1.21\n"

// RotationCompose is the container's compose file: it sees the backup folders and hl's lock
// files, has no network, and runs as the user.
func RotationCompose(r Rotation) (string, error) {
	inside := make([]rotation.Folder, len(r.Folders))
	for i, f := range r.Folders {
		f.Dir, f.Lock = path.Join(defaults.BackupMount, f.App), path.Join(defaults.RotationLocks, f.App)
		inside[i] = f
	}
	folders, err := json.Marshal(inside)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(header)
	fmt.Fprintf(&b, "name: %s\n\nservices:\n  %s:\n", r.Project, defaults.RotationService)
	fmt.Fprintf(&b, "    image: %s\n    build: %s\n", quote(r.Image), quote(dollar(r.BuildDir)))
	fmt.Fprintf(&b, "    restart: %s\n", defaults.ProxyRestart)
	fmt.Fprintf(&b, "    user: '%d:%d'\n", r.UID, r.GID)
	b.WriteString("    network_mode: none\n    read_only: true\n    cap_drop: [ALL]\n    security_opt: ['no-new-privileges:true']\n")
	fmt.Fprintf(&b, "    environment:\n      %s: %s\n    volumes:\n", defaults.RotationEnv, quote(dollar(string(folders))))
	mount := func(source, target string) {
		fmt.Fprintf(&b, "      - type: bind\n        source: %s\n        target: %s\n        bind:\n          create_host_path: false\n",
			quote(dollar(source)), quote(target))
	}
	mount(r.LockDir, defaults.RotationLocks)
	for i, f := range r.Folders {
		mount(f.Dir, inside[i].Dir)
	}
	return b.String(), nil
}
