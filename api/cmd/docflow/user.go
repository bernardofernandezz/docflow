package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"

	"docflow/internal/auth"
	"docflow/internal/config"
	"docflow/internal/db"
	"docflow/internal/store"
)

// userCommand manages accounts from the shell: handy for creating the first
// administrator on a headless server or recovering a lost password.
func userCommand(ctx context.Context, args []string) error {
	if len(args) == 0 {
		usage()
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	st := store.New(pool)

	fs := flag.NewFlagSet("docflow user "+args[0], flag.ExitOnError)
	email := fs.String("email", "", "e-mail do usuário")
	name := fs.String("name", "", "nome exibido")
	role := fs.String("role", store.RoleAdmin, "admin ou member")
	_ = fs.Parse(args[1:])

	switch args[0] {
	case "list":
		users, err := st.ListUsers(ctx)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "E-MAIL\tNOME\tPERFIL\tATIVO")
		for _, u := range users {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%v\n", u.Email, u.Name, u.Role, u.Active)
		}
		return tw.Flush()

	case "create":
		if *email == "" || *name == "" {
			return errors.New("informe -email e -name")
		}
		if *role != store.RoleAdmin && *role != store.RoleMember {
			return errors.New("-role deve ser admin ou member")
		}
		hash, err := askPassword()
		if err != nil {
			return err
		}
		u, err := st.CreateUser(ctx, store.NewUser{Email: *email, Name: *name, Role: *role, PasswordHash: hash})
		if errors.Is(err, store.ErrDuplicate) {
			return fmt.Errorf("já existe um usuário com o e-mail %s", store.NormalizeEmail(*email))
		}
		if err != nil {
			return err
		}
		_ = st.Record(ctx, store.Audit{Event: store.EventUserCreated, Actor: "cli",
			Details: map[string]any{"email": u.Email, "perfil": u.Role}})
		fmt.Printf("Usuário %s criado (%s).\n", u.Email, u.Role)
		return nil

	case "reset-password":
		if *email == "" {
			return errors.New("informe -email")
		}
		u, err := st.GetUserByEmail(ctx, *email)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("nenhum usuário com o e-mail %s", store.NormalizeEmail(*email))
		}
		if err != nil {
			return err
		}
		hash, err := askPassword()
		if err != nil {
			return err
		}
		if err := st.SetPassword(ctx, u.ID, hash, ""); err != nil {
			return err
		}
		_ = st.Record(ctx, store.Audit{Event: store.EventPasswordReset, Actor: "cli",
			Details: map[string]any{"email": u.Email}})
		fmt.Printf("Senha de %s redefinida. As sessões abertas foram encerradas.\n", u.Email)
		return nil
	}
	usage()
	return nil
}

// askPassword reads the new password twice from the terminal, or once from
// stdin when it is piped (docker compose exec -T ... < senha.txt).
func askPassword() (string, error) {
	var pw string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		first, err := prompt("Senha: ")
		if err != nil {
			return "", err
		}
		second, err := prompt("Repita a senha: ")
		if err != nil {
			return "", err
		}
		if first != second {
			return "", errors.New("as senhas não conferem")
		}
		pw = first
	} else {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		pw = strings.TrimRight(line, "\r\n")
	}
	if err := auth.ValidatePassword(pw); err != nil {
		return "", err
	}
	return auth.HashPassword(pw)
}

func prompt(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return string(b), err
}
