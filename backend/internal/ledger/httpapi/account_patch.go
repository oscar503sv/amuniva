package httpapi

import (
	"encoding/json"
	"encoding/json/jsontext"
	"net/http"

	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
)

func decodePatch(w http.ResponseWriter, r *http.Request) (ledger.AccountPatch, error) {
	var fields struct {
		Name              jsontext.Value `json:"name"`
		IncludeInOverview jsontext.Value `json:"includeInOverview"`
		CreditLimit       jsontext.Value `json:"creditLimit"`
		StatementDay      jsontext.Value `json:"statementDay"`
		DueDay            jsontext.Value `json:"dueDay"`
		CardColor         jsontext.Value `json:"cardColor"`
	}
	var patch ledger.AccountPatch
	if err := httpx.DecodeStrictNullableJSON(w, r, &fields); err != nil {
		return patch, accountJSONError(err)
	}
	if err := decodeChange(fields.Name, "name", false, &patch.Name); err != nil {
		return patch, err
	}
	if err := decodeChange(fields.IncludeInOverview, "includeInOverview", false, &patch.IncludeInOverview); err != nil {
		return patch, err
	}
	patch.CreditLimit.Set = len(fields.CreditLimit) != 0
	if err := decodeChange(fields.CreditLimit, "creditLimit", true, &patch.CreditLimit.Value); err != nil {
		return patch, err
	}
	patch.StatementDay.Set = len(fields.StatementDay) != 0
	if err := decodeChange(fields.StatementDay, "statementDay", true, &patch.StatementDay.Value); err != nil {
		return patch, err
	}
	if err := decodeChange(fields.CardColor, "cardColor", false, &patch.CardColor); err != nil {
		return patch, err
	}
	patch.DueDay.Set = len(fields.DueDay) != 0
	return patch, decodeChange(fields.DueDay, "dueDay", true, &patch.DueDay.Value)
}

func decodeChange[T any](raw jsontext.Value, field string, nullable bool, target **T) error {
	if len(raw) == 0 {
		return nil
	}
	if (!nullable && raw.Kind() == 'n') || json.Unmarshal(raw, target) != nil {
		return ledger.ValidationError(field)
	}
	return nil
}
