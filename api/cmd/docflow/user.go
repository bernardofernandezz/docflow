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

// userCommand manages accounts from the shell, e.g. to create the first
// administrator on a headless server or to recover a lost password.
func userCommand(ctx context.Context, args []string) error {
	if len(args) == 0 {
		usage()
	}
	st, closeDB, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer closeDB()

	flags := flag.NewFlagSet("docflow user "+args[0], flag.ExitOnError)
	email := flags.String("email", "", "e-mail do usuário")
	name := flags.String("name", "", "nome exibido")
	role := flags.String("role", store.RoleAdmin, "admin ou member")
	_ = flags.Parse(args[1:])

	switch args[0] {
	case "list":
		return printUsers(ctx, st)
	case "create":
		return createUser(ctx, st, *email, *name, *role)
	case "reset-password":
		return resetPassword(ctx, st, *email)
	}
	usage()
	return nil
}

func openStore(ctx context.Context) (*store.Store, func(), error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	if err := db.Migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("migrate: %w", err)
	}
	return store.New(pool), pool.Close, nil
}

func printUsers(ctx context.Context, st *store.Store) error {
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
}

func createUser(ctx context.Context, st *store.Store, email, name, role string) error {
	if email == "" || name == "" {
		return errors.New("informe -email e -name")
	}
	if role != store.RoleAdmin && role != store.RoleMember {
		return errors.New("-role deve ser admin ou member")
	}
	hash, err := askPassword()
	if err != nil {
		return err
	}
	u, err := st.CreateUser(ctx, store.NewUser{Email: email, Name: name, Role: role, PasswordHash: hash})
	if errors.Is(err, store.ErrDuplicate) {
		return fmt.Errorf("já existe um usuário com o e-mail %s", store.NormalizeEmail(email))
	}
	if err != nil {
		return err
	}
	_ = st.Record(ctx, store.Audit{Event: store.EventUserCreated, Actor: "cli",
		Details: map[string]any{"email": u.Email, "perfil": u.Role}})
	fmt.Printf("Usuário %s criado (%s).\n", u.Email, u.Role)
	return nil
}

func resetPassword(ctx context.Context, st *store.Store, email string) error {
	if email == "" {
		return errors.New("informe -email")
	}
	u, err := st.GetUserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("nenhum usuário com o e-mail %s", store.NormalizeEmail(email))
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

// askPassword asks twice on a terminal, or reads one line when stdin is piped
// (docker compose exec -T ... < senha.txt), and returns the password's hash.
func askPassword() (string, error) {
	read := readPipedPassword
	if term.IsTerminal(int(os.Stdin.Fd())) {
		read = readTypedPassword
	}
	pw, err := read()
	if err != nil {
		return "", err
	}
	if err := auth.ValidatePassword(pw); err != nil {
		return "", err
	}
	return auth.HashPassword(pw)
}

func readTypedPassword() (string, error) {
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
	return first, nil
}

func readPipedPassword() (string, error) {
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func prompt(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return string(b), err
}
