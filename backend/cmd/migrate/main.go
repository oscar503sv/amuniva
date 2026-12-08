// Command migrate runs the pinned goose CLI with the Compose migration secret.
package main

import (
	"log/slog"
	"net/url"
	"os"
	"syscall"

	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

func main() {
	if _, set := os.LookupEnv("DB_MIGRATE_PASSWORD_FILE"); !set {
		slog.Error("DB_MIGRATE_PASSWORD_FILE is required")
		os.Exit(1)
	}
	dsn, err := config.DatabaseURL(os.LookupEnv, "DB_MIGRATE_URL", "DB_MIGRATE_PASSWORD_FILE", "app_migrator")
	if err != nil {
		slog.Error("migration configuration failed", "error", err)
		os.Exit(1)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		slog.Error("invalid DB_MIGRATE_URL")
		os.Exit(1)
	}
	password, ok := u.User.Password()
	if !ok || password == "" {
		slog.Error("migration password is required")
		os.Exit(1)
	}
	u.User = url.User("app_migrator")

	// The password exists only in the environment of the goose process, outside
	// the DSN, argv and Docker container configuration. Exec preserves signals.
	const goose = "/goose"
	args := []string{goose, "-env=none", "-dir", "/migrations", "up"}
	env := []string{"GOOSE_DRIVER=postgres", "GOOSE_DBSTRING=" + u.String(), "PGPASSWORD=" + password}
	if err := syscall.Exec(goose, args, env); err != nil { // #nosec G204 -- Fixed binary and arguments.
		slog.Error("could not start goose")
		os.Exit(1)
	}
}
