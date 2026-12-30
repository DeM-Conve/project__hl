// Command service is the backup rotation container (see package rotation). hl generates its
// compose file and gives it the folders in defaults.RotationEnv.
package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/rotation"
)

func main() {
	var folders []rotation.Folder
	if err := json.Unmarshal([]byte(os.Getenv(defaults.RotationEnv)), &folders); err != nil {
		log.Fatalf("%s: %v", defaults.RotationEnv, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for _, f := range folders {
		log.Printf("%s: keeping %d backups", f.App, f.Keep)
	}
	rotation.Watch(ctx, folders, defaults.RotationInterval, log.Printf)
}
