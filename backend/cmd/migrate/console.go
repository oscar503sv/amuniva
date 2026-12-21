package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
)

// Bind the approval to two immutable identities, even if an email changes hands.
func recoverConsole(lookup lookupEnv, in io.Reader) error {
	scanner := bufio.NewScanner(in)
	var ids [2]pgtype.UUID
	for i := range ids {
		if !scanner.Scan() || ids[i].Scan(scanner.Text()) != nil || ids[i].String() != scanner.Text() || ids[i].Bytes == [16]byte{} {
			return errors.New("expected current Owner and successor UUIDs on separate lines")
		}
	}
	if ids[0] == ids[1] || scanner.Scan() || scanner.Err() != nil {
		return errors.New("expected exactly two distinct account UUIDs")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := openMigratePool(ctx, lookup)
	if err != nil {
		return err
	}
	defer pool.Close()
	ok, err := db.RecoverConsole(ctx, pool, ids[0], ids[1])
	if err != nil {
		return errors.New("console recovery failed")
	}
	if !ok {
		return errors.New("check sole Owner and verified active successor")
	}
	return nil
}
