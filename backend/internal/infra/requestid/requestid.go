// Package requestid transporta el identificador de solicitud HTTP por el
// contexto, sin depender de net/http, para que servicios y auditoría lo usen.
package requestid

import (
	"context"
	"regexp"
)

// Pattern es la forma aceptada de un identificador de solicitud. Es la misma
// que valida el middleware HTTP y el CHECK de amuniva.audit_events.
var Pattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

type contextKey struct{}

// Valid informa si id cumple Pattern.
func Valid(id string) bool {
	return Pattern.MatchString(id)
}

// With devuelve un contexto derivado que transporta id. El llamador debe
// validarlo antes con Valid; el middleware HTTP solo propaga IDs validados.
func With(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

// FromContext devuelve el identificador transportado o "" si no existe.
func FromContext(ctx context.Context) string {
	id, _ := ctx.Value(contextKey{}).(string)
	return id
}
