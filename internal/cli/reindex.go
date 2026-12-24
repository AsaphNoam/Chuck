package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/AsaphNoam/Chuck/internal/config"
	persistindex "github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// claimOffline proves that no server uses the home and, on Linux, keeps one
// from starting until the claim is released. A pidfile that cannot be inspected
// is never proof that the server is offline.
func claimOffline(home string) (*dashboardClaim, error) {
	_, owner, err := inspectDashboard(home)
	if err != nil {
		return nil, fmt.Errorf("cannot inspect dashboard pidfile before reindex: %w", err)
	}
	if owner == ownerLive {
		return nil, fmt.Errorf("chuck server is running — stop it before reindex " +
			"(reindex rebuilds the archive index and must be the sole DB writer)")
	}
	return claimDashboard(home)
}

func newReindexCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reindex",
		Short: "Rebuild the archive/search index from raw transcript logs",
		RunE: func(cmd *cobra.Command, _ []string) error {
			log := newLogger()
			cfgStore, err := config.New()
			if err != nil {
				return err
			}
			if err := cfgStore.EnsureLayout(); err != nil {
				return err
			}
			// reindex opens its own writer and replaces conversation projections — running
			// it against a live server violates the sole-writer invariant and can
			// corrupt/rewind live archive data. Refuse rather than warn. A record
			// whose process ended does not block repair.
			claim, err := claimOffline(cfgStore.Home())
			if err != nil {
				return err
			}
			defer claim.release()
			if _, err := resolvePreparedConfig(cfgStore, log); err != nil {
				return err
			}
			st, err := state.Open(cfgStore.Home())
			if err != nil {
				return err
			}
			defer st.Close()
			// The receipt store, not the delivery marker, decides whether a
			// pending-write prompt enters rebuilt search (TS-01.R54).
			transcript.SetPromptVisibility(st.ChatPromptVisibility)
			defer transcript.SetPromptVisibility(nil)
			if err := persistindex.Reindex(cfgStore.Home(), st.DB()); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "reindexed archive")
			return nil
		},
	}
}
