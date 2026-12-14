package providercli

import (
	"context"
	"fmt"
	"text/tabwriter"

	"github.com/luo303/mindos/backend/internal/mcp"
)

// runList prints one row per provider with the live configured/state flags.
// Client secrets are sealed ciphertext in the DB and are deliberately not
// selected here: the view stays credential-free (NFR-01).
func runList(ctx context.Context, o Options) error {
	providers := make([]mcp.Provider, 0)
	if err := o.DB.WithContext(ctx).Order("sort_order, id").Find(&providers).Error; err != nil {
		return fmt.Errorf("list MCP providers: %w", err)
	}

	w := tabwriter.NewWriter(o.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SLUG\tCONFIGURED\tENABLED\tNAME")
	for _, p := range providers {
		fmt.Fprintf(w, "%s\t%t\t%t\t%s\n",
			p.Slug, p.Configured(), p.Enabled, p.Name)
	}
	return w.Flush()
}