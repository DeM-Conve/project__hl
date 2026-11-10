package cli

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/DeM-Conve/project__hl/internal/compose"
)

func composeCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "compose <app> [--] <args...>",
		Short: "Run docker compose on an app exactly as hl does (its files, hl's override, project name, env)",
		Long: `Run any docker compose command on an app with the files, project name and
environment hl uses, so exec, run, ps, top, cp or pull see the same project
as hl up. Everything after the app name goes to docker compose as it is; hl
exits with its exit status.

  hl compose my-app ps
  hl compose my-app exec db psql -U postgres
  hl compose my-app run --rm web ./manage.py migrate`,
		Args:              cobra.MinimumNArgs(2),
		ValidArgsFunction: completeApp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, err := load()
			if err != nil {
				return err
			}
			name, rest := args[0], args[1:]
			if rest[0] == "--" {
				rest = rest[1:]
			}
			if _, err := targets(cfg, []string{name}); err != nil {
				return err
			}
			inv, err := containers(ctx)
			if err != nil {
				return err
			}
			if err := inv.mine(cfg, cfg.ProjectName(name), name); err != nil {
				return err
			}
			p, err := prepared(ctx, cfg, name)
			if err != nil {
				return err
			}
			p.Stdin, p.Stdout, p.Stderr = stdin, stdout, stderr // interactive: exec, run
			err = p.Run(ctx, rest...)
			var ce *compose.Error
			if errors.As(err, &ce) && ce.Code > 0 {
				return &exitStatus{code: ce.Code} // compose already said why
			}
			return err
		},
	}
	// Flags after the app name are docker compose's.
	c.Flags().SetInterspersed(false)
	return c
}
