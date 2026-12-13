package providercli

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// runSetEnabled flips the .enabled column for a provider. It exists as a
// convenience wrapper over a one-column UPDATE; the table itself is not a hard
// gate, and the same effect can be reached directly in psql. A disabled state
// never deletes existing connections — it only stops new connects and marks
// the row "部署方未配置" in the UI.
func runSetEnabled(ctx context.Context, o Options, args []string, enabled bool) error {
	verb := "enable"
	if !enabled {
		verb = "disable"
	}
	if len(args) != 1 {
		return fmt.Errorf("usage: mcp-provider %s <slug>", verb)
	}
	slug := args[0]
	if !slugRe.MatchString(slug) || len(slug) > 64 {
		return fmt.Errorf("invalid slug %q: expects ^[a-z0-9]+(-[a-z0-9]+)*$ and at most 64 bytes", slug)
	}
	if o.Cipher == nil {
		return fmt.Errorf("%s %s: no cipher configured (programming error in mcp-provider main)", verb, slug)
	}

	row, err := loadProvider(ctx, o.DB, slug)
	if err != nil {
		return fmt.Errorf("%s %s: %w", verb, slug, err)
	}
	res := o.DB.WithContext(ctx).Model(&row).Update("enabled", enabled)
	if res.Error != nil {
		return fmt.Errorf("%s %s: %w", verb, slug, res.Error)
	}
	word := "enabled"
	if !enabled {
		word = "disabled"
	}
	fmt.Fprintf(o.Stdout, "%s %s: %s\n", verb, slug, word)
	return nil
}

// runDelete removes a provider row. mcp_connections.provider references
// mcp_providers(id) ON DELETE RESTRICT, so a provider that still backs a
// connection cannot be dropped: we COUNT first for a friendly message, then
// rely on TranslateError turning the FK violation into gorm.ErrForeignKeyViolated.
func runDelete(ctx context.Context, o Options, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: mcp-provider delete <slug>")
	}
	slug := args[0]
	if !slugRe.MatchString(slug) || len(slug) > 64 {
		return fmt.Errorf("invalid slug %q: expects ^[a-z0-9]+(-[a-z0-9]+)*$ and at most 64 bytes", slug)
	}

	row, err := loadProvider(ctx, o.DB, slug)
	if err != nil {
		return fmt.Errorf("delete %s: %w", slug, err)
	}

	// COUNT first: gives a message that names the remediation, instead of the
	// raw RESTRICT error a user would have to look up.
	var refs int64
	if err := o.DB.WithContext(ctx).Model(&connectionRef{}).Where("provider = ?", row.ID).Count(&refs).Error; err != nil {
		return fmt.Errorf("delete %s: count referencing connections: %w", slug, err)
	}
	if refs > 0 {
		return fmt.Errorf(
			"delete %s: %d connection(s) still reference this provider; stop and disconnect users (or delete their connections) first",
			slug, refs)
	}

	res := o.DB.WithContext(ctx).Exec("DELETE FROM mcp_providers WHERE id = ?", row.ID)
	if res.Error != nil {
		// Belt and suspenders: if a connection slipped in between COUNT and
		// DELETE, the FK violation surfaces here.
		return fmt.Errorf("delete %s: %w", slug, deleteError(res.Error))
	}
	fmt.Fprintf(o.Stdout, "delete %s: ok\n", slug)
	return nil
}

// connectionRef is a narrow row used only to COUNT references against the
// provider FK. It intentionally names no columns so gorm's Count never reads
// a row's data.
type connectionRef struct{}

func (connectionRef) TableName() string { return "mcp_connections" }

// deleteError maps the gorm/pg escaped FK error to a readable hint.
func deleteError(err error) error {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, gorm.ErrForeignKeyViolated) || errors.As(err, &pgErr) && pgErr.Code == "23503":
		return errors.New("provider is still referenced by connections; stop/disconnect users first")
	default:
		return err
	}
}