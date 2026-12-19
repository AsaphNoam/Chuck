package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	persistindex "github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// serverRunning reports whether a chuck server appears to be running by
// checking the pidfile and probing the process with signal 0. A pidfile read
// error is distinct from an absent file: callers must not treat an
// uninspectable pidfile as proof that the server is offline.
func serverRunning(home string) (bool, error) {
	info, ok, err := readPidfile(home)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	return processAlive(info.PID), nil
}

func newReindexCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reindex",
		Short: "Rebuild the archive/search index from raw transcript logs",
		RunE: func(cmd *cobra.Command, _ []string) error {
			log := newLogger()
			cfgStore, _, err := resolveConfig(log)
			if err != nil {
				return err
			}
			// reindex opens its own writer and replaces conversation projections — running
			// it against a live server violates the sole-writer invariant and can
			// corrupt/rewind live archive data. Refuse rather than warn. A stale
			// pidfile is handled by serverRunning's signal-0 liveness probe, so a
			// stale pidfile does not block repair. Inspection errors fail closed
			// because they cannot establish that no server is running.
			running, err := serverRunning(cfgStore.Home())
			if err != nil {
				return fmt.Errorf("cannot inspect dashboard pidfile before reindex: %w", err)
			}
			if running {
				return fmt.Errorf("chuck server is running — stop it before reindex " +
					"(reindex rebuilds the archive index and must be the sole DB writer)")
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
