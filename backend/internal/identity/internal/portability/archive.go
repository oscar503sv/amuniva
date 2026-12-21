package portability

import (
	"archive/zip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
)

const readme = `Amuniva — export_version 1
ES
data.json contiene los datos originales, con una lista por CSV (UTF-8 con BOM).
Importes USD en texto decimal de dos posiciones. Los importes negativos se
generan desde enteros. Un apóstrofo protege el texto peligroso en los CSV.
Vacío puede significar null. Fechas civiles en la zona del perfil (time_zone),
instantes en UTC (Z). *_id enlaza UUID públicos, ledger_ref enlaza cuentas del
libro dentro del ZIP. *_member usa self o un alias exclusivo de este archivo.
*_at indica el instante del hecho, *_date la fecha civil. annual_rate_e4 es
el porcentaje anual × 10000. basis_points son centésimas de punto porcentual.
share es tu parte, payer_total el total si pagaste. net positivo significa
por cobrar. Las partidas (debit, credit) explican los movimientos, no las
sumes de nuevo. reversal_of enlaza al original. Guarda el archivo en privado.

EN
data.json holds the original data with one array per CSV (UTF-8 with BOM).
USD amounts are fixed two-place decimal strings. Negative amounts come from
integers. An apostrophe protects risky CSV text. Empty fields may mean null.
Civil dates use the profile time_zone. Timestamps use UTC (Z). *_id links
public UUIDs, ledger_ref links ledger accounts within this ZIP. *_member uses
self for you. Each counterparty appears as "Integrante" followed by a
hexadecimal identifier unique to this file.
*_at denotes an instant, *_date a civil date.
annual_rate_e4 is the annual percentage × 10000. basis_points are hundredths
of a percentage point. share is your portion, payer_total the total if you
paid. Positive net means receivable. Postings (debit, credit) explain movements.
Do not add them again. reversal_of links to the original. Keep this file private.

Archivos y columnas / Files and columns
`

type budgetWriter struct {
	dst  io.Writer
	left int
}

func (w *budgetWriter) Write(p []byte) (int, error) {
	if len(p) > w.left {
		return 0, errors.New("export size limit exceeded")
	}
	w.left -= len(p)
	return w.dst.Write(p)
}

type snapshot struct {
	tx          pgx.Tx
	user, space pgtype.UUID
	key         [32]byte
}

// Write scans one pgx row at a time, twice under the same snapshot. ZIP
// entries cannot be interleaved. No second archive or temporary file is held.
func Write(ctx context.Context, tx pgx.Tx, dst io.Writer, user, space pgtype.UUID, zone string, now time.Time) error {
	s := snapshot{tx: tx, user: user, space: space}
	rand.Read(s.key[:])
	z := zip.NewWriter(dst)
	out := &budgetWriter{left: 64 << 20}
	var guide strings.Builder
	guide.WriteString(readme)
	for _, e := range entities {
		file, err := z.Create(e.name + ".csv")
		if err != nil {
			return err
		}
		out.dst = file
		if _, err = io.WriteString(out, "\ufeff"); err != nil {
			return err
		}
		csvOut := csv.NewWriter(out)
		err = s.scan(ctx, e, func(header []string) error {
			fmt.Fprintf(&guide, "%s.csv — %s\n  %s\n", e.name, e.description, strings.Join(header, ", "))
			return csvOut.Write(header)
		}, func(_ []string, row []any) error {
			cells := make([]string, len(row))
			for i, v := range row {
				cells[i] = csvCell(v)
			}
			return csvOut.Write(cells)
		})
		if err != nil {
			return err
		}
		csvOut.Flush()
		if err = csvOut.Error(); err != nil {
			return err
		}
	}
	file, err := z.Create("README.txt")
	if err != nil {
		return err
	}
	out.dst = file
	if _, err = io.WriteString(out, guide.String()); err != nil {
		return err
	}
	file, err = z.Create("data.json")
	if err != nil {
		return err
	}
	out.dst = file
	if _, err = io.WriteString(out, `{"export_version":1,"generated_at":`); err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	if err = enc.Encode(now.UTC()); err != nil {
		return err
	}
	if _, err = io.WriteString(out, `,"time_zone":`); err != nil {
		return err
	}
	if err = enc.Encode(zone); err != nil {
		return err
	}
	for _, e := range entities {
		if _, err = fmt.Fprintf(out, `,"%s":[`, e.name); err != nil {
			return err
		}
		first := true
		err = s.scan(ctx, e, nil, func(header []string, row []any) error {
			if !first {
				if _, err := io.WriteString(out, ","); err != nil {
					return err
				}
			}
			first = false
			obj := make(map[string]any, len(row))
			for i, v := range row {
				obj[header[i]] = v
			}
			return enc.Encode(obj)
		})
		if err != nil {
			return err
		}
		if _, err = io.WriteString(out, "]"); err != nil {
			return err
		}
	}
	if _, err = io.WriteString(out, "}"); err != nil {
		return err
	}
	return z.Close()
}

func (s *snapshot) scan(ctx context.Context, e entity, header func([]string) error, emit func([]string, []any) error) error {
	id := s.space
	if e.byUser {
		id = s.user
	}
	rows, err := s.tx.Query(ctx, e.sql, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	fields := rows.FieldDescriptions()
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = strings.TrimSuffix(f.Name, "_minor")
	}
	if header != nil {
		if err := header(names); err != nil {
			return err
		}
	}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, err := rows.Values()
		if err != nil {
			return err
		}
		for i, v := range row {
			row[i], err = s.value(fields[i].Name, fields[i].DataTypeOID, v)
			if err != nil {
				return err
			}
		}
		if err := emit(names, row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Only this type can bypass the CSV text guard for a leading minus.
type decimal string

func (s *snapshot) value(name string, oid uint32, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	if strings.HasSuffix(name, "_minor") {
		n, ok := v.(int64)
		if !ok {
			return nil, errors.New("unexpected amount type")
		}
		return decimal(money.Format(n, 2)), nil
	}
	if strings.HasSuffix(name, "_member") {
		id, ok := v.([16]byte)
		if !ok {
			return nil, errors.New("unexpected member type")
		}
		if id == s.user.Bytes {
			return "self", nil
		}
		mac := hmac.New(sha256.New, s.key[:])
		mac.Write(id[:])
		return fmt.Sprintf("Integrante %x", mac.Sum(nil)[:8]), nil
	}
	switch x := v.(type) {
	case [16]byte:
		return (pgtype.UUID{Bytes: x, Valid: true}).String(), nil
	case time.Time:
		if oid == pgtype.DateOID {
			return x.Format(time.DateOnly), nil
		}
		return x.UTC().Format(time.RFC3339Nano), nil
	case string, bool, int16, int32, int64:
		return v, nil
	default:
		return nil, errors.New("unexpected export type")
	}
}

func csvCell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case decimal:
		return string(x)
	}
	text := fmt.Sprint(v)
	if len(text) > 0 && strings.ContainsRune("=+-@\t\r\n", rune(text[0])) {
		return "'" + text
	}
	return text
}
