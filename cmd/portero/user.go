package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/pabloalaniz/portero/internal/adapters/passwords"
	"github.com/pabloalaniz/portero/internal/adapters/timing"
	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/usecase"
)

func newUserCmd() *cobra.Command {
	var dbURL string
	cmd := &cobra.Command{
		Use:   "user",
		Short: "Usuarios de la interfaz web (serve)",
		Long: `Alta y mantenimiento de los usuarios de la interfaz web. No hay registro
público: el primer administrador se crea con este comando.`,
	}
	cmd.PersistentFlags().StringVar(&dbURL, "db", "", "URL de Postgres (default: "+app.DatabaseURLEnv+")")
	withAuth := func(ctx context.Context, fn func(*usecase.Auth) error) error {
		d, err := app.ConnectPostgres(ctx, dbURL)
		if err != nil {
			return err
		}
		defer d.Close()
		a, err := usecase.NewAuth(d, d, passwords.Bcrypt{}, timing.System{})
		if err != nil {
			return err
		}
		return fn(a)
	}

	var name string
	var admin bool
	add := &cobra.Command{
		Use:   "add <email>",
		Short: "Crea un usuario (pide la contraseña; o por stdin con --password-stdin)",
		Example: `  portero user add vos@ejemplo.com --admin --name "Vos"
  echo "$CLAVE" | portero user add bot@ejemplo.com --password-stdin`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pw, err := readPassword(cmd)
			if err != nil {
				return err
			}
			role := domain.RoleUser
			if admin {
				role = domain.RoleAdmin
			}
			return withAuth(cmd.Context(), func(a *usecase.Auth) error {
				u, err := a.CreateUser(cmd.Context(), args[0], name, pw, role)
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "usuario %s creado (%s)\n", u.Email, u.Role)
				return nil
			})
		},
	}
	add.Flags().StringVar(&name, "name", "", "nombre para mostrar")
	add.Flags().BoolVar(&admin, "admin", false, "administrador (cobertura, jobs y usuarios)")
	add.Flags().Bool("password-stdin", false, "leer la contraseña de stdin (una línea)")

	passwd := &cobra.Command{
		Use:   "passwd <email>",
		Short: "Cambia la contraseña y cierra las sesiones abiertas",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pw, err := readPassword(cmd)
			if err != nil {
				return err
			}
			return withAuth(cmd.Context(), func(a *usecase.Auth) error {
				if err := a.SetPassword(cmd.Context(), args[0], pw); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "contraseña actualizada")
				return nil
			})
		},
	}
	passwd.Flags().Bool("password-stdin", false, "leer la contraseña de stdin (una línea)")

	status := func(use, short string, disabled bool) *cobra.Command {
		return &cobra.Command{
			Use: use + " <email>", Short: short, Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return withAuth(cmd.Context(), func(a *usecase.Auth) error {
					return a.SetDisabled(cmd.Context(), args[0], disabled)
				})
			},
		}
	}

	setRole := &cobra.Command{
		Use: "role <email> admin|user", Short: "Cambia el rol de un usuario", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := domain.ParseRole(args[1])
			if err != nil {
				return err
			}
			return withAuth(cmd.Context(), func(a *usecase.Auth) error { return a.SetRole(cmd.Context(), args[0], r) })
		},
	}

	list := &cobra.Command{
		Use: "list", Short: "Lista los usuarios",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withAuth(cmd.Context(), func(a *usecase.Auth) error {
				us, err := a.Users(cmd.Context())
				if err != nil {
					return err
				}
				tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
				fmt.Fprintln(tw, "email\tnombre\trol\testado\talta")
				for _, u := range us {
					st := "activo"
					if !u.Active() {
						st = "desactivado"
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", u.Email, u.Name, u.Role, st, u.CreatedAt.Local().Format("2006-01-02"))
				}
				return tw.Flush()
			})
		},
	}

	cmd.AddCommand(add, passwd, list, setRole,
		status("disable", "Desactiva un usuario y cierra sus sesiones", true),
		status("enable", "Reactiva un usuario", false))
	return cmd
}

// readPassword lee la contraseña de stdin (--password-stdin) o la pide dos
// veces sin eco en la terminal.
func readPassword(cmd *cobra.Command) (string, error) {
	if fromStdin, _ := cmd.Flags().GetBool("password-stdin"); fromStdin {
		line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), domain.ValidatePassword(strings.TrimRight(line, "\r\n"))
	}
	fd := int(os.Stdin.Fd()) //nolint:gosec // G115: descriptor de archivo, entra en int
	if !term.IsTerminal(fd) {
		return "", errors.New("stdin no es una terminal: usá --password-stdin")
	}
	ask := func(prompt string) (string, error) {
		fmt.Fprint(cmd.ErrOrStderr(), prompt)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(cmd.ErrOrStderr())
		return string(b), err
	}
	p1, err := ask("Contraseña: ")
	if err != nil {
		return "", err
	}
	if err := domain.ValidatePassword(p1); err != nil {
		return "", err
	}
	p2, err := ask("Repetila: ")
	if err != nil {
		return "", err
	}
	if p1 != p2 {
		return "", errors.New("las contraseñas no coinciden")
	}
	return p1, nil
}
