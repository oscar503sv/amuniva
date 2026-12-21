package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
)

func restoreAccount(args []string, lookup lookupEnv, out io.Writer) error {
	flags := flag.NewFlagSet("restore-account", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	user := flags.String("user", "", "account UUID")
	operator := flags.String("operator", "", "operator ID")
	reason := flags.String("reason", "", "reason code and case reference")
	var id pgtype.UUID
	if flags.Parse(args) != nil || flags.NArg() != 0 || id.Scan(*user) != nil || !id.Valid || id.Bytes == [16]byte{} ||
		!regexp.MustCompile("^[A-Za-z0-9_-]{3,64}$").MatchString(*operator) ||
		!regexp.MustCompile("^(OWNER_REQUEST|UNAUTHORIZED_REQUEST)-[A-Za-z0-9_-]{1,64}$").MatchString(*reason) {
		return errors.New("usage: migrate restore-account --user UUID --operator STAFF_ID --reason OWNER_REQUEST-CASE_ID|UNAUTHORIZED_REQUEST-CASE_ID")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := openMigratePool(ctx, lookup)
	if err != nil {
		return err
	}
	defer pool.Close()
	ok, err := db.RestoreAccount(ctx, pool, id, *operator, *reason)
	if err != nil {
		return errors.New("restoration failed")
	}
	if !ok {
		return errors.New("no pending deletion within the grace period")
	}
	_, err = io.WriteString(out, "Account restored. Sign-in required.\n")
	return err
}
