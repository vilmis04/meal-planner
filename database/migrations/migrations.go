package migrations

import (
	"context"
	"embed"
	"io/fs"
	"path"
	"strings"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/session"
)

// The schema as plain SQL files, one per change, in the order their names sort. They were written for Supabase and
// run here unchanged after sql/20261001000000_supabase_compat.sql, which supplies what Supabase provided.
//
//go:embed sql/*.sql
var sqlFiles embed.FS

// All lists every migration. Laravel runs them in name order, so the framework's own tables come first.
var All = append([]db.Migration{
	{Name: "0001_01_01_000001_create_sessions_table", Run: session.CreateTable},
	{Name: "0001_01_01_000002_create_cache_table", Run: cache.CreateTables},
	{Name: "0001_01_01_000003_create_jobs_table", Run: queue.CreateTables},
}, sqlMigrations()...)

func sqlMigrations() []db.Migration {
	names, err := fs.Glob(sqlFiles, "sql/*.sql")
	if err != nil {
		panic(err)
	}

	migrations := make([]db.Migration, 0, len(names))
	for _, name := range names {
		migrations = append(migrations, db.Migration{
			Name: strings.TrimSuffix(path.Base(name), ".sql"),
			Run:  runSQLFile(name),
		})
	}

	return migrations
}

// runSQLFile sends a file's statements to PostgreSQL as written, in the migration's transaction. database/sql with no
// arguments uses the simple query protocol, which runs several statements at once and leaves `$$` bodies alone.
func runSQLFile(name string) func(context.Context) error {
	return func(ctx context.Context) error {
		statements, err := sqlFiles.ReadFile(name)
		if err != nil {
			return err
		}

		_, err = db.From(ctx).ExecContext(ctx, string(statements))

		return err
	}
}
